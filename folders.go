package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// The wire protocol addresses an approved root by an opaque, revocable ID.
// Only folder basenames and paths relative to that root leave this device.
type destination struct {
	Root string `json:"root"`
	Path string `json:"path"`
}
type remoteFolder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type listing struct {
	Files   []fileInfo     `json:"files,omitempty"`
	Skipped int            `json:"skipped,omitempty"`
	Roots   []remoteFolder `json:"roots"`
	Dirs    []string       `json:"dirs"`
	Error   string         `json:"error,omitempty"`
	Revoked bool           `json:"revoked,omitempty"`
}

func validChild(name string) bool {
	return utf8.ValidString(name) && name != "" && name != "." && name != ".." && name == cleanName(name) &&
		!strings.ContainsAny(name, "/\\:") && filepath.IsLocal(name) && !strings.HasSuffix(name, ".")
}
func (a *app) openDestination(peerID string, target destination) (*os.Root, error) {
	return a.openAuthorized(peerID, target, false)
}
func (a *app) openAuthorized(peerID string, target destination, download bool) (*os.Root, error) {
	a.mu.Lock()
	grants := a.trusted[peerID].Roots
	a.mu.Unlock()
	invalid := errors.New("目录不可用或未获授权，请重新选择接收目录")
	var base, volume string
	for _, g := range grants {
		if g.ID == target.Root {
			base, volume = g.Path, g.Volume
			break
		}
	}
	if base == "" || len(target.Path) > 2048 || strings.Count(target.Path, "/") > 100 {
		return nil, invalid
	}
	// Home grants exclude top-level dot directories, even for a request
	// that did not use the folder picker.
	if strings.HasPrefix(target.Path, ".") && base == linuxHome() {
		return nil, invalid
	}
	if driveRoot(base) != "" {
		id, err := driveVolume(base)
		if err != nil || volume != "" && id != volume {
			return nil, errors.New("原磁盘不可用或盘符已更换，请接收方检查授权")
		}
	}
	actual, err := filepath.EvalSymlinks(base)
	if err != nil || actual != base {
		return nil, invalid
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, invalid
	}
	if target.Path != "" {
		config, _ := os.Stat(filepath.Dir(a.config))
		for _, part := range strings.Split(target.Path, "/") {
			if !validChild(part) {
				root.Close()
				return nil, invalid
			}
			s, err := root.Lstat(part)
			if err != nil || isLink(s) || !s.IsDir() || (download && !shareable(s)) || (config != nil && os.SameFile(s, config)) {
				root.Close()
				return nil, invalid
			}
			next, err := root.OpenRoot(part)
			root.Close()
			if err != nil {
				return nil, invalid
			}
			root = next
		}
	}
	return root, nil
}

func (a *app) listFolders(peerID string, target *destination) listing {
	a.mu.Lock()
	roots := a.trusted[peerID].Roots
	a.mu.Unlock()
	if len(roots) == 0 {
		return listing{Revoked: true, Error: "对方尚未授权或已取消授权，请重新配对"}
	}
	out := listing{Dirs: []string{}}
	home := linuxHome()
	for _, g := range roots {
		label := filepath.Base(g.Path)
		if g.Path == home {
			label = "主目录"
		} else if driveRoot(g.Path) != "" {
			label = filepath.VolumeName(g.Path)
		}
		out.Roots = append(out.Roots, remoteFolder{g.ID, label})
	}
	if target == nil || target.Root == "" {
		return out
	}
	dir, err := a.openDestination(peerID, *target)
	if err != nil {
		return listing{Error: err.Error()}
	}
	defer dir.Close()
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return listing{Error: "无法列出这个目录的子文件夹"}
	}
	config, _ := os.Stat(filepath.Dir(a.config))
	for _, d := range entries {
		if !d.IsDir() || !validChild(d.Name()) || (dir.Name() == home && strings.HasPrefix(d.Name(), ".")) {
			continue
		}
		if info, err := dir.Lstat(d.Name()); err == nil && info.IsDir() && !isLink(info) && (config == nil || !os.SameFile(info, config)) {
			out.Dirs = append(out.Dirs, d.Name())
			if len(out.Dirs) > maxFiles {
				return listing{Error: "子文件夹数量过多，请选择其他接收目录"}
			}
		}
	}
	sort.Strings(out.Dirs)
	return out
}
func (a *app) remoteFolders(ctx context.Context, p peer, target *destination) (listing, error) {
	return a.queryFolders(ctx, p, target, "folders")
}
func (a *app) queryFolders(ctx context.Context, p peer, target *destination, kind string) (listing, error) {
	var out listing
	if kind == "shared" && p.Version < 4 {
		return out, errors.New("请将对方的轻传升级至 2.2 后再下载")
	}
	a.mu.Lock()
	ok := a.trusted[p.ID].CanSend
	a.mu.Unlock()
	if !ok {
		return out, errors.New("请先配对设备")
	}
	c, err := a.dial(ctx, p.Addr, p.ID)
	if err != nil {
		return out, err
	}
	defer c.Close()
	if err = writeFrame(c, request{Greeting: a.identity(), Type: kind, Target: target}); err != nil {
		return out, err
	}
	if err = readFrame(c, &out); err != nil {
		return out, errors.New("无法获取目录，请确认对方已升级并保持在线")
	}
	if out.Revoked {
		a.rememberRecipient(p, false)
	}
	if out.Error != "" {
		return out, errors.New(truncate(cleanName(out.Error), 250))
	}
	return out, nil
}
