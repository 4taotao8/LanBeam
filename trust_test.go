package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func connect(t *testing.T, a, b *testNode) peer {
	t.Helper()
	_, err := a.addPeer(t.Context(), formatAddr("127.0.0.1", b.port), "")
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.peers[b.id]
}
func authorize(t *testing.T, a, b *testNode, folders ...string) {
	t.Helper()
	authorizePair(t, a, b, connect(t, a, b), nil, folders)
}
func startPair(t *testing.T, a, b *testNode, p peer) (*pairing, *pairing, <-chan error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- a.requestPair(t.Context(), p) }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		before, after := a.snapshot().Pair, b.snapshot().Pair
		if before != nil && after != nil {
			if before.Code != after.Code || !after.Incoming || before.Incoming || after.Peer != a.id {
				t.Fatal("wrong pairing state")
			}
			return before, after, done
		}
		if time.Now().After(deadline) {
			t.Fatal("pairing timeout")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func authorizePair(t *testing.T, a, b *testNode, p peer, local, folders []string) {
	t.Helper()
	before, after, done := startPair(t, a, b, p)
	if before.Duplex != (p.Version >= 3) || before.Duplex != after.Duplex {
		t.Fatal("unexpected pairing mode")
	}
	if err := b.answerPair(after.ID, true, folders); err != nil {
		t.Fatal(err)
	}
	if before.Duplex {
		if err := a.answerPair(before.ID, true, local); err != nil {
			t.Fatal(err)
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !a.snapshot().Trusted[b.id].CanSend || len(b.snapshot().Trusted[a.id].Roots) != len(folders) {
		t.Fatal("permissions missing")
	}
}
func awaitUpload(t *testing.T, result <-chan error) {
	t.Helper()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("direct send did not complete without confirmation")
	}
}

func TestPairRestartAndDirectFolder(t *testing.T) {
	homeA, homeB := t.TempDir(), t.TempDir()
	var idA, idB string
	var oldPort int
	t.Run("authorize", func(t *testing.T) {
		a, b := nodeAt(t, "电脑", homeA), nodeAt(t, "笔记本", homeB)
		idA, idB, oldPort = a.id, b.id, b.port
		authorize(t, a, b, b.folder)
	})
	a, b := nodeAt(t, "新的名称", homeA), nodeAt(t, "另一台", homeB)
	if a.id != idA || b.id != idB {
		t.Fatal("device ID changed")
	}
	p := connect(t, a, b)
	t.Logf("previous endpoint %d, new endpoint %d", oldPort, b.port)
	if len(a.snapshot().Trusted[b.id].Roots) != 0 || b.snapshot().Trusted[a.id].CanSend {
		t.Fatal("unexpected reciprocal grant")
	}
	folder := filepath.Join(b.folder, "资料 2026")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.folder, "私有文件.txt"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	roots, err := a.remoteFolders(t.Context(), p, nil)
	if err != nil || len(roots.Roots) != 1 {
		t.Fatal(roots, err)
	}
	target := destination{Root: roots.Roots[0].ID}
	list, err := a.remoteFolders(t.Context(), p, &target)
	if err != nil || len(list.Dirs) != 1 || list.Dirs[0] != "资料 2026" {
		t.Fatal(list, err)
	}
	result, _ := json.Marshal(list)
	if strings.Contains(string(result), "私有文件") || strings.Contains(string(result), homeB) {
		t.Fatal("local data leaked")
	}
	target.Path = "资料 2026"
	files := []fileInfo{{"项目/", 0}, {"项目/空目录/", 0}, {"项目/子文件夹/", 0}, {"项目/子文件夹/内容.txt", 5}, {"项目/空文件", 0}}
	for i := 0; i < 2; i++ {
		awaitUpload(t, a.upload(t, b, files, strings.NewReader("hello"), &target, nil))
		name := "项目"
		if i > 0 {
			name += " (1)"
		}
		root := filepath.Join(folder, name)
		assertBytes(t, root, "子文件夹/内容.txt", []byte("hello"))
		assertBytes(t, root, "空文件", nil)
		if st, err := os.Stat(filepath.Join(root, "空目录")); err != nil || !st.IsDir() {
			t.Fatal("missing empty directory", err)
		}
	}
	if !b.snapshot().Jobs[0].Direct {
		t.Fatal("manual confirmation unexpectedly requested")
	}
	if err := b.editAccess(a.id, nil, true); err != nil {
		t.Fatal(err)
	}
	if _, err := b.openDestination(a.id, target); err == nil {
		t.Fatal("access after revoke")
	}
	if _, err := a.remoteFolders(t.Context(), p, &target); err == nil {
		t.Fatal("stale remote access")
	}
	if a.snapshot().Trusted[b.id].CanSend {
		t.Fatal("revoked device still marked writable")
	}
}

func TestFolderBoundaries(t *testing.T) {
	a, b := pair(t)
	other := startNode(t, "甲的电脑")
	authorize(t, a, b, b.folder)
	target := destination{Root: b.snapshot().Trusted[a.id].Roots[0].ID}
	if _, err := b.openDestination(other.id, target); err == nil {
		t.Fatal("same name granted access")
	}
	if len(b.listFolders(other.id, nil).Roots) > 0 {
		t.Fatal("unpaired device can list folders")
	}
	for _, name := range []string{"..", "../outside", "./a", "a/..", "/tmp", `C:\temp`, "a//b"} {
		target.Path = name
		if dir, err := b.openDestination(a.id, target); err == nil {
			dir.Close()
			t.Fatal("unexpected access to", name)
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(t.TempDir(), filepath.Join(b.folder, "link")); err != nil {
			t.Fatal(err)
		}
		target.Path = "link"
		if _, err := b.openDestination(a.id, target); err == nil {
			t.Fatal("followed link")
		}
	}
	for _, path := range []string{"../file", "a/../../file", "/home/file", `D:\file`, "missing/file", "x//y", "../"} {
		if _, err := validateManifest([]fileInfo{{path, 0}}); err == nil {
			t.Fatal("invalid path allowed", path)
		}
	}
}
func TestNativeDrop(t *testing.T) {
	a, b := pair(t)
	authorize(t, a, b, b.folder)
	source := filepath.Join(t.TempDir(), "资料 空格")
	if err := os.MkdirAll(filepath.Join(source, "子目录"), 0700); err != nil {
		t.Fatal(err)
	}
	sample := bytes.Repeat([]byte("hello"), 1024*512)
	file := filepath.Join(source, "子目录", "hello world.txt")
	if err := os.WriteFile(file, sample, 0600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		paths := dropPaths("file:///tmp/file%201\r\nhttps://example.com\r\nfile://other/root\r\n")
		if fmt.Sprint(paths) != "[/tmp/file 1]" {
			t.Fatal("URI decode", paths)
		}
		if err := os.Symlink(t.TempDir(), filepath.Join(source, "忽略链接")); err != nil {
			t.Fatal(err)
		}
	}
	item, err := a.stage(source, true)
	if err != nil || item.Size != int64(len(sample)) || item.Count != 3 {
		t.Fatal("selection", item, err)
	}
	for _, ref := range item.refs {
		f, err := ref.open()
		if err != nil {
			t.Fatal("prepare:", err)
		}
		f.Close()
	}
	if len(a.snapshot().Drops) != 1 || len(a.snapshot().Drops) != 0 {
		t.Fatal("drop not delivered exactly once")
	}
	target := &destination{Root: b.snapshot().Trusted[a.id].Roots[0].ID}
	awaitUpload(t, a.upload(t, b, []fileInfo{{"extra", 4}}, strings.NewReader("test"), target, []string{item.ID}))
	if job := a.snapshot().Jobs[0]; job.State != "done" {
		t.Fatalf("send: %+v; receive: %+v", job, b.snapshot().Jobs)
	}
	assertBytes(t, b.folder, "extra", []byte("test"))
	assertBytes(t, b.folder, "资料 空格/子目录/hello world.txt", sample)
	if err := os.WriteFile(file, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, ref := range item.refs {
		if f, err := ref.open(); err == nil {
			f.Close()
			t.Fatal("changed file sent")
		}
	}
}

func TestUpdatedEndpoint(t *testing.T) {
	a, b := pair(t)
	authorize(t, a, b, b.folder)
	a.mu.Lock()
	old := a.peers[b.id]
	old.seen = time.Now().Add(-10 * time.Second)
	a.peers[b.id] = old
	a.mu.Unlock()
	a.remember(b.identity(), net.IPv4(127, 0, 0, 2), false)
	s := a.snapshot()
	if len(s.Peers) != 1 || !strings.HasPrefix(s.Peers[0].Addr, "127.0.0.2") || !s.Trusted[s.Peers[0].ID].CanSend {
		t.Fatal("address change broke pairing")
	}
}

func TestTwoWayPairing(t *testing.T) {
	homeA, homeB := t.TempDir(), t.TempDir()
	t.Run("single request", func(t *testing.T) {
		a, b := nodeAt(t, "甲", homeA), nodeAt(t, "乙", homeB)
		authorizePair(t, a, b, connect(t, a, b), []string{a.folder}, []string{b.folder})
	})
	a, b := nodeAt(t, "电脑甲", homeA), nodeAt(t, "电脑乙", homeB)
	for _, s := range [][2]*testNode{{a, b}, {b, a}} {
		sender, receiver := s[0], s[1]
		list, err := sender.remoteFolders(t.Context(), connect(t, sender, receiver), nil)
		if err != nil || len(list.Roots) != 1 {
			t.Fatal(list, err)
		}
		target := &destination{Root: list.Roots[0].ID}
		awaitUpload(t, sender.upload(t, receiver, []fileInfo{{"file", 4}}, strings.NewReader("test"), target, nil))
		assertBytes(t, receiver.folder, "file", []byte("test"))
		if !receiver.snapshot().Jobs[0].Direct {
			t.Fatal("confirmation requested")
		}
	}
	if err := a.editAccess(b.id, nil, false); err != nil {
		t.Fatal(err)
	}
	if !a.snapshot().Trusted[b.id].CanSend || len(a.snapshot().Trusted[b.id].Roots) != 0 {
		t.Fatal("directions not independent")
	}
	if _, err := b.remoteFolders(t.Context(), connect(t, b, a), nil); err == nil {
		t.Fatal("revoke ineffective")
	}
	if _, err := a.remoteFolders(t.Context(), connect(t, a, b), nil); err != nil {
		t.Fatal("other direction revoked", err)
	}
}
func TestPairDeclined(t *testing.T) {
	for _, cancelFirst := range []bool{false, true} {
		a, b := pair(t)
		left, right, done := startPair(t, a, b, connect(t, a, b))
		if err := b.answerPair(right.ID, true, nil); err == nil {
			t.Fatal("receiver needs a directory")
		}
		if err := a.answerPair(left.ID, true, []string{a.folder}); err != nil {
			t.Fatal(err)
		}
		if !a.snapshot().Pair.Waiting || len(a.snapshot().Trusted)+len(b.snapshot().Trusted) > 0 {
			t.Fatal("premature trust")
		}
		if cancelFirst {
			if err := a.answerPair(left.ID, false, nil); err != nil {
				t.Fatal(err)
			}
		} else if err := b.answerPair(right.ID, false, nil); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("request accepted")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("cancellation stalled")
		}
		deadline := time.Now().Add(2 * time.Second)
		for b.snapshot().Pair != nil && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if a.snapshot().Pair != nil || b.snapshot().Pair != nil || len(a.snapshot().Trusted)+len(b.snapshot().Trusted) > 0 {
			t.Fatal("pairing not cancelled")
		}
	}
}
func TestLegacyPairing(t *testing.T) {
	a, b := pair(t)
	p := connect(t, a, b)
	p.Version = 2
	authorizePair(t, a, b, p, nil, []string{b.folder})
	if b.snapshot().Trusted[a.id].CanSend || len(a.snapshot().Trusted[b.id].Roots) > 0 {
		t.Fatal("legacy pairing granted reverse access")
	}
}
