package main

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

// Local paths never arrive from the web UI. A chooser or a desktop drop
// creates a short-lived token, bound to the files that were actually selected.
type sourceItem struct {
	ID        string `json:"native"`
	Name      string `json:"name"`
	Directory bool   `json:"dir"`
	Size      int64  `json:"size"`
	Count     int    `json:"count"`
	Skipped   int    `json:"skipped"`
	files     []fileInfo
	refs      map[int]localFile
	created   time.Time
}
type localFile struct {
	scope *os.Root // borrowed for the duration of a trusted download
	root  string
	path  string
	info  os.FileInfo
}

func (f localFile) open() (*os.File, error) {
	r := f.scope
	if r == nil {
		var err error
		r, err = os.OpenRoot(f.root)
		if err != nil {
			return nil, err
		}
		defer r.Close()
	}
	current, err := r.Lstat(f.path)
	if err != nil || !current.Mode().IsRegular() || (f.scope != nil && !shareable(current)) || !os.SameFile(current, f.info) {
		return nil, errors.New("文件已移动或替换")
	}
	file, err := r.Open(f.path)
	if err != nil {
		return nil, err
	}
	s, err := file.Stat()
	if err != nil || !os.SameFile(s, f.info) || s.Size() != f.info.Size() || !s.ModTime().Equal(f.info.ModTime()) {
		file.Close()
		return nil, errors.New("文件已变化，请重新选择")
	}
	return file, nil
}

func prepareSource(path string) (sourceItem, error) {
	var item sourceItem
	if !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`) || filepath.Dir(path) == path {
		return item, errors.New("请选择本地文件或文件夹")
	}
	path = filepath.Clean(path)
	top, err := os.Lstat(path)
	if err != nil {
		return item, err
	}
	if isLink(top) || (!top.IsDir() && !top.Mode().IsRegular()) {
		return item, errors.New("请直接选择文件或文件夹，不能选择链接")
	}
	base := filepath.Dir(path)
	if top.IsDir() {
		base = path
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return item, err
	}
	defer root.Close()
	item = sourceItem{ID: randomID(), Name: top.Name(), Directory: top.IsDir(), created: time.Now(), refs: make(map[int]localFile)}
	start := top.Name()
	if top.IsDir() {
		start = "."
	}
	err = fs.WalkDir(root.FS(), start, func(rel string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Windows directory enumeration can defer resolving file IDs until
		// after the walk has closed the directory. Capture the ID now.
		var info fs.FileInfo
		if runtime.GOOS == "windows" && !d.IsDir() {
			info, err = root.Lstat(filepath.FromSlash(rel))
		} else {
			info, err = d.Info()
		}
		if err != nil {
			return err
		}
		if isLink(info) || (!info.IsDir() && !info.Mode().IsRegular()) {
			item.Skipped++
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if len(item.files) >= maxFiles {
			return fmt.Errorf("文件和文件夹总数超过 %d，请分批发送", maxFiles)
		}
		name := rel
		if top.IsDir() {
			name = top.Name()
			if rel != "." {
				name += "/" + rel
			}
		}
		if !utf8.ValidString(name) || strings.Contains(name, `\`) || len(name) > 2047 {
			return errors.New("文件路径过长或包含不支持的字符")
		}
		entry := fileInfo{Name: name}
		if info.IsDir() {
			entry.Name += "/"
		} else {
			entry.Size = info.Size()
			item.refs[len(item.files)] = localFile{root: base, path: filepath.FromSlash(rel), info: info}
			item.Size += entry.Size
		}
		item.files = append(item.files, entry)
		return nil
	})
	item.Count = len(item.files)
	return item, err
}

func (a *app) stage(path string, drop bool) (sourceItem, error) {
	item, err := prepareSource(path)
	if err != nil {
		return item, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	stored := 0
	for id, src := range a.sources {
		if time.Since(src.created) > 6*time.Hour {
			delete(a.sources, id)
			continue
		}
		stored += src.Count
	}
	if stored+item.Count > 3*maxFiles {
		return item, errors.New("待发文件过多，请先清空文件列表")
	}
	a.sources[item.ID] = item
	if drop {
		a.drops = append(a.drops, item)
	}
	return item, nil
}

func dropPaths(payload string) []string {
	var paths []string
	for _, line := range strings.Split(payload, "\n") {
		u, err := url.Parse(strings.TrimSuffix(line, "\r"))
		if err != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") || u.User != nil || !filepath.IsAbs(u.Path) || strings.ContainsRune(u.Path, 0) {
			continue
		}
		paths = append(paths, u.Path)
	}
	return paths
}
func (a *app) handleDrop(data string) {
	paths := dropPaths(data)
	var msg string
	if len(paths) == 0 {
		msg = "没有收到本地文件，请从文件管理器拖入"
	}
	if len(paths) > maxFiles {
		msg = "文件过多，请分批拖入"
		paths = nil
	}
	for _, p := range paths {
		if _, err := a.stage(p, true); err != nil {
			msg = err.Error()
		}
	}
	if msg != "" {
		a.mu.Lock()
		a.dropError = msg
		a.mu.Unlock()
	}
}
func (a *app) expandSources(files []fileInfo, ids []string) ([]fileInfo, map[int]localFile, error) {
	refs := map[int]localFile{}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, id := range ids {
		item, ok := a.sources[id]
		if !ok {
			return nil, nil, errors.New("文件选择已失效，请重新拖入")
		}
		if len(files)+item.Count > maxFiles {
			return nil, nil, errors.New("文件过多，请分批发送")
		}
		for index, ref := range item.refs {
			refs[len(files)+index] = ref
		}
		files = append(files, item.files...)
	}
	return files, refs, nil
}
