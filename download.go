package main

import (
	"context"
	"crypto/tls"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// All three operations (browse, select, stream) use the same local root.
// Only names relative to it are accepted on the wire.
func shareable(info os.FileInfo) bool {
	name := filepath.Base(info.Name())
	return validChild(name) && !strings.HasPrefix(name, ".") && !isLink(info) &&
		!systemEntry(info) && (info.Mode().IsRegular() || info.IsDir())
}

func shareEntry(name string, info os.FileInfo) fileInfo {
	if info.IsDir() {
		return fileInfo{Name: name + "/"}
	}
	return fileInfo{Name: name, Size: info.Size()}
}

func (a *app) sharedFiles(id string, target *destination) listing {
	if target == nil || target.Root == "" {
		return a.listFolders(id, nil)
	}
	dir, err := a.openAuthorized(id, *target, true)
	if err != nil {
		return listing{Error: err.Error()}
	}
	defer dir.Close()
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return listing{Error: "无法读取共享目录，请检查对方的目录权限"}
	}
	config, _ := os.Stat(filepath.Dir(a.config))
	var out listing
	for _, entry := range entries {
		s, err := dir.Lstat(entry.Name())
		if err != nil || !shareable(s) || (config != nil && os.SameFile(s, config)) {
			out.Skipped++
			continue
		}
		out.Files = append(out.Files, shareEntry(entry.Name(), s))
		if len(out.Files) > maxFiles {
			return listing{Error: "目录中项目过多，请在对方电脑上细分共享目录"}
		}
	}
	sort.SliceStable(out.Files, func(i, k int) bool { return out.Files[i].dir() && !out.Files[k].dir() })
	if !a.stillShared(id, target.Root) {
		return listing{Error: "目录授权已更新，请重新选择"}
	}
	return out
}

func (a *app) stillShared(id, root string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, g := range a.trusted[id].Roots {
		if g.ID == root {
			return true
		}
	}
	return false
}

// Selections contain immediate children, never a remote absolute path.
// The owner constructs the recursive manifest from local directory entries.
func selection(items []fileInfo) (map[string]fileInfo, error) {
	if len(items) == 0 || len(items) > maxFiles {
		return nil, errors.New("请先选择要下载的项目")
	}
	requested := make(map[string]fileInfo, len(items))
	for _, item := range items {
		name := strings.TrimSuffix(item.Name, "/")
		_, dup := requested[name]
		if dup || !validChild(name) || strings.HasPrefix(name, ".") || item.Size < 0 || (item.dir() && item.Size != 0) {
			return nil, errors.New("下载项目无效，请重新选择")
		}
		requested[name] = item
	}
	return requested, nil
}

type downloadPlan struct {
	Files   []fileInfo `json:"files,omitempty"`
	Skipped int        `json:"skipped,omitempty"`
	Error   string     `json:"error,omitempty"`
}

func (a *app) planDownload(root *os.Root, items []fileInfo) (downloadPlan, map[int]localFile, error) {
	var plan downloadPlan
	requested, err := selection(items)
	if err != nil {
		return plan, nil, err
	}
	refs := make(map[int]localFile)
	config, _ := os.Stat(filepath.Dir(a.config))
	unavailable := errors.New("项目已变化或不可读取，请刷新目录后重试")
	for _, item := range items {
		start := strings.TrimSuffix(item.Name, "/")
		err = fs.WalkDir(root.FS(), start, func(rel string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || a.ctx.Err() != nil {
				return unavailable
			}
			local := filepath.FromSlash(rel)
			info, err := root.Lstat(local)
			if err != nil {
				return unavailable
			}
			if !shareable(info) || (config != nil && os.SameFile(info, config)) {
				if rel == start {
					return unavailable
				}
				plan.Skipped++
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			entry := shareEntry(rel, info)
			if rel == start && entry != requested[start] {
				return unavailable
			}
			if len(plan.Files) >= maxFiles || len(rel) > 2047 || strings.Count(rel, "/") > 100 {
				return errors.New("目录过深或项目过多，请分批下载")
			}
			if !info.IsDir() {
				refs[len(plan.Files)] = localFile{scope: root, path: local, info: info}
			}
			plan.Files = append(plan.Files, entry)
			return nil
		})
		if err != nil {
			return plan, nil, err
		}
	}
	return plan, refs, nil
}

func (a *app) serveDownload(c *tls.Conn, p peer, target *destination, items []fileInfo) {
	fail := func(msg string) { writeFrame(c, downloadPlan{Error: msg}) }
	if target == nil || p.Version < 4 {
		fail("请重新选择下载目录")
		return
	}
	root, err := a.openAuthorized(p.ID, *target, true)
	if err != nil {
		fail(err.Error())
		return
	}
	defer root.Close()
	c.SetDeadline(time.Now().Add(idleTimeout))
	plan, refs, err := a.planDownload(root, items)
	if err != nil {
		fail(err.Error())
		return
	}
	j, err := a.newJob("send", p, plan.Files)
	if err != nil {
		fail(err.Error())
		return
	}
	defer j.cancel()
	defer context.AfterFunc(j.ctx, func() { c.NetConn().Close() })()
	a.mu.Lock()
	j.Pull, j.Direct, j.Skipped, j.sources, j.target = true, true, plan.Skipped, refs, target
	a.mu.Unlock()
	defer func() { j.sources = nil }()
	// Closing or editing an authorization during scanning must invalidate
	// both the manifest and any data that has not been sent yet.
	if !a.stillShared(p.ID, target.Root) {
		fail("目录授权已更新")
		a.finish(j, "cancelled", "目录授权已更新")
		return
	}
	if writeFrame(c, plan) != nil {
		a.finish(j, "failed", "无法发送下载清单")
		return
	}
	if !a.readReply(j, c, "ready") {
		return
	}
	a.send(j, c, nil, nil)
}

// Reject a response that adds an unselected top-level file or folder.
func checkPlan(requested map[string]fileInfo, files []fileInfo) error {
	if _, err := validateManifest(files); err != nil {
		return err
	}
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		key := strings.TrimSuffix(f.Name, "/")
		if seen[key] || strings.HasPrefix(path.Base(key), ".") || !validChild(path.Base(key)) {
			return errors.New("对方返回了无效的下载清单")
		}
		seen[key] = true
		if !strings.Contains(key, "/") {
			if wanted, ok := requested[key]; !ok || wanted != f {
				return errors.New("下载内容已变更，请刷新目录")
			}
			delete(requested, key)
		}
	}
	if len(requested) > 0 {
		return errors.New("下载清单不完整，请刷新目录")
	}
	return nil
}

func (a *app) download(ctx context.Context, p peer, target *destination, items []fileInfo, folder string) error {
	a.mu.Lock()
	allowed := a.trusted[p.ID].CanSend
	if folder == "" {
		folder = a.prefs.Folder
	}
	a.mu.Unlock()
	if !allowed || target == nil || target.Root == "" {
		return errors.New("请先选择对方授权的目录")
	}
	if p.Version < 4 {
		return errors.New("请将对方的轻传升级至 2.2 后再下载")
	}
	requested, err := selection(items)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(folder) || strings.HasPrefix(folder, `\\`) {
		return errors.New("请选择本机保存位置")
	}
	if err = checkFolder(folder); err != nil {
		return err
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return errors.New("本机保存位置不可用")
	}
	started := false
	defer func() {
		if !started {
			root.Close()
		}
	}()
	c, err := a.dial(ctx, p.Addr, p.ID)
	if err != nil {
		return errors.New("无法连接对方设备，请刷新后重试")
	}
	defer func() {
		if !started {
			c.Close()
		}
	}()
	defer context.AfterFunc(ctx, func() { c.NetConn().Close() })()
	c.SetDeadline(time.Now().Add(idleTimeout))
	if err = writeFrame(c, request{Type: "pull", Greeting: a.identity(), Target: target, Files: items}); err != nil {
		return errors.New("无法发送下载请求")
	}
	var plan downloadPlan
	if err = readFrame(c, &plan); err != nil {
		return errors.New("无法获取下载清单，请确认对方在线")
	}
	if plan.Error != "" {
		return errors.New(truncate(cleanName(plan.Error), 240))
	}
	if err = checkPlan(requested, plan.Files); err != nil {
		return err
	}
	j, err := a.newJob("receive", p, plan.Files)
	if err != nil {
		return err
	}
	a.mu.Lock()
	j.Folder, j.Destination, j.Pull, j.Direct, j.Skipped = folder, folder, true, true, plan.Skipped
	a.mu.Unlock()
	started = true
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		defer root.Close()
		defer c.Close()
		defer j.cancel()
		defer context.AfterFunc(j.ctx, func() { c.NetConn().Close() })()
		a.receivePayload(j, c, root)
	}()
	return nil
}
