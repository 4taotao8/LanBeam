package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSharedDownload(t *testing.T) {
	homeA, homeB := t.TempDir(), t.TempDir()
	t.Run("previously paired", func(t *testing.T) {
		a, b := nodeAt(t, "下载端", homeA), nodeAt(t, "共享端", homeB)
		previous := connect(t, a, b)
		previous.Version = 3
		authorizePair(t, a, b, previous, nil, []string{b.folder})
	})
	a, b := nodeAt(t, "下载端", homeA), nodeAt(t, "共享端", homeB)
	p := connect(t, a, b)
	dir := filepath.Join(b.folder, "课程 资料", "练习")
	if err := os.MkdirAll(filepath.Join(dir, "空文件夹"), 0700); err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte("Hello world"), 90000)
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(b.folder, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("课程 资料/练习/中文.txt", data)
	write("课程 资料/练习/.hidden", data)
	write("零字节", nil)
	write("sample.txt", []byte("abc"))
	write(".private", data)
	if runtime.GOOS != "windows" {
		if err := os.Symlink(t.TempDir(), filepath.Join(dir, "link")); err != nil {
			t.Fatal(err)
		}
	}
	listing, err := a.queryFolders(t.Context(), p, nil, "shared")
	if err != nil || len(listing.Roots) != 1 {
		t.Fatal(listing, err)
	}
	target := destination{Root: listing.Roots[0].ID}
	list, err := a.queryFolders(t.Context(), p, &target, "shared")
	if err != nil || len(list.Files) != 3 || list.Files[0].Name != "课程 资料/" || list.Skipped != 1 {
		t.Fatal(list, err)
	}
	if err := a.download(t.Context(), p, &target, list.Files, ""); err != nil {
		t.Fatal(err)
	}
	received := a.wait(t, "receive", "done")
	sent := b.wait(t, "send", "done")
	if !received.Pull || !sent.Pull || received.Skipped < 1 || sent.Done != int64(len(data)+3) || received.Total != sent.Total || sent.Total != sent.Done {
		t.Fatal(received, sent)
	}
	assertBytes(t, a.folder, "课程 资料/练习/中文.txt", data)
	assertBytes(t, a.folder, "sample.txt", []byte("abc"))
	assertBytes(t, a.folder, "零字节", nil)
	if st, err := os.Stat(filepath.Join(a.folder, "课程 资料/练习/空文件夹")); err != nil || !st.IsDir() {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a.folder, "课程 资料/练习/.hidden")); !os.IsNotExist(err) {
		t.Fatal("unexpected hidden item")
	}
	target.Path = "课程 资料/练习"
	children, err := a.queryFolders(t.Context(), p, &target, "shared")
	if err != nil || len(children.Files) != 2 {
		t.Fatal(children, err)
	}
	alt := t.TempDir()
	if err := os.WriteFile(filepath.Join(alt, "中文.txt"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	a.action("", "clear")
	if err := a.download(t.Context(), p, &target, children.Files[1:], alt); err != nil {
		t.Fatal(err)
	}
	a.wait(t, "receive", "done")
	assertBytes(t, alt, "中文.txt", []byte("original"))
	assertBytes(t, alt, "中文 (1).txt", data)
	if err := b.editAccess(a.id, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := a.download(t.Context(), p, &target, children.Files[1:], alt); err == nil {
		t.Fatal("revoked authorization still usable")
	}
}
func TestSharedDownloadBounds(t *testing.T) {
	a, b := pair(t)
	authorize(t, a, b, b.folder)
	p := connect(t, a, b)
	target := destination{Root: b.snapshot().Trusted[a.id].Roots[0].ID}
	other := startNode(t, "未配对")
	if list := b.sharedFiles(other.id, &target); list.Error == "" {
		t.Fatal("untrusted device")
	}
	if _, err := a.queryFolders(t.Context(), peer{Version: 3, ID: b.id}, nil, "shared"); err == nil {
		t.Fatal("unsupported protocol")
	}
	if err := os.Mkdir(filepath.Join(b.folder, ".private"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".private", "..", "../outside", "/absolute"} {
		target.Path = name
		if _, err := a.queryFolders(t.Context(), p, &target, "shared"); err == nil {
			t.Fatal("unexpected directory", name)
		}
	}
	target.Path = ""
	for _, name := range []string{"a/b", "../file", "C:/file", "/tmp", "..", ".private/"} {
		if err := a.download(t.Context(), p, &target, []fileInfo{{name, 0}}, ""); err == nil {
			t.Fatal(name)
		}
	}
	for _, files := range [][]fileInfo{{{"other", 0}}, {{"item", 3}}, {{"item", 0}, {"another", 2}}, {{"item", 0}, {"item", 0}}} {
		if checkPlan(map[string]fileInfo{"item": {Name: "item"}}, files) == nil {
			t.Fatal("unrequested content", files)
		}
	}
}
func TestDownloadRevokeDuringTransfer(t *testing.T) {
	a, b := pair(t)
	authorize(t, a, b, b.folder)
	p := connect(t, a, b)
	target := destination{Root: b.snapshot().Trusted[a.id].Roots[0].ID}
	if err := os.WriteFile(filepath.Join(b.folder, "file"), []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := a.dial(t.Context(), p.Addr, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := writeFrame(c, request{Greeting: a.identity(), Type: "pull", Target: &target, Files: []fileInfo{{"file", 4}}}); err != nil {
		t.Fatal(err)
	}
	var plan downloadPlan
	if err := readFrame(c, &plan); err != nil || len(plan.Files) != 1 {
		t.Fatal(plan, err)
	}
	if err := b.editAccess(a.id, []string{t.TempDir()}, false); err != nil {
		t.Fatal(err)
	}
	j := b.wait(t, "send", "cancelled")
	if !strings.Contains(j.Message, "授权") {
		t.Fatal(j)
	}
	c.SetReadDeadline(time.Now().Add(2 * time.Second))
	var buf [1]byte
	if n, err := c.Read(buf[:]); n != 0 || err == nil || os.IsTimeout(err) {
		t.Fatal("connection not closed", n, err)
	}
}
