package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type testNode struct {
	*app
	ui     *localUI
	server *httptest.Server
	folder string
}

func startNode(t *testing.T, name string) *testNode {
	t.Helper()
	return nodeAt(t, name, t.TempDir())
}
func nodeAt(t *testing.T, name, home string) *testNode {
	a, err := newApp(filepath.Join(home, "LanBeam", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(home, "收到的文件")
	if err := a.savePrefs(preferences{name, folder}); err != nil {
		t.Fatal(err)
	}
	if p := loadPrefs(a.config); p.Name != name || p.Folder != folder {
		t.Fatal("settings did not persist", p)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a.port = l.Addr().(*net.TCPAddr).Port
	a.workers.Add(1)
	go func() { defer a.workers.Done(); a.serveLAN(l) }()
	s := httptest.NewUnstartedServer(nil)
	ui := newUI(a, s.Listener.Addr().String())
	s.Config.Handler = ui.handler()
	s.Start()
	t.Cleanup(func() { a.stop(); s.Close(); a.workers.Wait() })
	return &testNode{a, ui, s, folder}
}

func pair(t *testing.T) (*testNode, *testNode) {
	t.Helper()
	a := startNode(t, "甲的电脑")
	b := startNode(t, "乙的电脑")
	id, err := a.addPeer(t.Context(), formatAddr("127.0.0.1", b.port), "")
	if err != nil || id != b.id {
		t.Fatal("manual connection", id, err)
	}
	if len(b.snapshot().Peers) != 1 || b.snapshot().Peers[0].ID != a.id {
		t.Fatal("device missing at recipient")
	}
	return a, b
}
func (n *testNode) wait(t *testing.T, direction, state string) transfer {
	t.Helper()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		for _, j := range n.snapshot().Jobs {
			if j.Direction == direction && j.State == state {
				return j
			}
		}
		time.Sleep(12 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s %s, got %+v", direction, state, n.snapshot().Jobs)
	return transfer{}
}

func (n *testNode) begin(t *testing.T, other *testNode, files []fileInfo, source io.Reader) <-chan error {
	t.Helper()
	return n.upload(t, other, files, source, nil, nil)
}
func (n *testNode) upload(t *testing.T, other *testNode, files []fileInfo, source io.Reader, target *destination, native []string) <-chan error {
	reader, writer := io.Pipe()
	mp := multipart.NewWriter(writer)
	manifest, _ := json.Marshal(map[string]any{"peer": other.id, "files": files, "target": target, "native": native})
	offer, err := http.NewRequestWithContext(t.Context(), "POST", n.server.URL+"/api/offer", bytes.NewReader(manifest))
	if err != nil {
		t.Fatal(err)
	}
	offer.Header.Set("X-LanBeam", n.ui.token)
	req, err := http.NewRequestWithContext(t.Context(), "POST", n.server.URL+"/api/send", reader)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mp.FormDataContentType())
	req.Header.Set("X-LanBeam", n.ui.token)
	req.Header.Set("Origin", n.server.URL)
	done := make(chan error, 1)
	go func() {
		res, err := n.server.Client().Do(offer)
		if err != nil {
			done <- err
			return
		}
		var ticket struct{ ID string }
		err = json.NewDecoder(res.Body).Decode(&ticket)
		res.Body.Close()
		if err != nil || res.StatusCode != 200 {
			done <- fmt.Errorf("offer status %d: %v", res.StatusCode, err)
			return
		}
		if ticket.ID == "" {
			done <- nil
			return
		}
		req.URL.RawQuery = "id=" + ticket.ID
		go func() {
			defer writer.Close()
			for _, f := range files {
				if f.dir() {
					continue
				}
				w, err := mp.CreateFormFile("file", "payload")
				if err != nil {
					return
				}
				if _, err = io.CopyN(w, source, f.Size); err != nil {
					return
				}
			}
			mp.Close()
		}()
		resp, err := n.server.Client().Do(req)
		if err == nil {
			defer resp.Body.Close()
			b, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != 200 {
				err = fmt.Errorf("upload %d: %s", resp.StatusCode, b)
			}
		}
		done <- err
	}()
	return done
}
func assertBytes(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	read, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil || !bytes.Equal(read, data) {
		t.Fatalf("unexpected data in %s (%d bytes) %v", name, len(read), err)
	}
}
func TestBidirectional(t *testing.T) {
	a, b := pair(t)
	original := []byte("keep me")
	if err := os.WriteFile(filepath.Join(b.folder, "资料.txt"), original, 0600); err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte("\x00\xff传输测试"), 100000)
	ab := a.begin(t, b, []fileInfo{{"资料.txt", int64(len(data))}, {"空文件", 0}, {"资料.txt", 4}}, io.MultiReader(bytes.NewReader(data), strings.NewReader("test")))
	ba := b.begin(t, a, []fileInfo{{"hello.txt", 5}}, strings.NewReader("hello"))
	ra := a.wait(t, "receive", "pending")
	rb := b.wait(t, "receive", "pending")
	if ra.Code != b.wait(t, "send", "pending").Code || rb.Code != a.wait(t, "send", "pending").Code || len(ra.Code) != 6 {
		t.Fatal("session codes mismatch")
	}
	if entries, _ := os.ReadDir(b.folder); len(entries) != 1 {
		t.Fatal("wrote before consent")
	}
	if err := a.action(ra.ID, "accept"); err != nil {
		t.Fatal(err)
	}
	if err := b.action(rb.ID, "accept"); err != nil {
		t.Fatal(err)
	}
	for _, ch := range []<-chan error{ab, ba} {
		if err := <-ch; err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []*testNode{a, b} {
		n.wait(t, "receive", "done")
		sent := n.wait(t, "send", "done")
		if sent.Total != sent.Done {
			t.Fatal("progress mismatch")
		}
	}
	assertBytes(t, b.folder, "资料.txt", original)
	assertBytes(t, b.folder, "资料 (1).txt", data)
	assertBytes(t, b.folder, "空文件", nil)
	assertBytes(t, b.folder, "资料 (2).txt", []byte("test"))
	assertBytes(t, a.folder, "hello.txt", []byte("hello"))
	b.action("", "clear")
	if len(b.snapshot().Jobs) != 0 {
		t.Fatal("history not cleared")
	}
	assertBytes(t, b.folder, "资料 (1).txt", data)
}
func TestRefuseOrCancel(t *testing.T) {
	for _, mode := range []string{"reject", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			a, b := pair(t)
			result := a.begin(t, b, []fileInfo{{"x", 6}}, strings.NewReader("secret"))
			r := b.wait(t, "receive", "pending")
			s := a.wait(t, "send", "pending")
			if mode == "reject" {
				b.action(r.ID, "reject")
				a.wait(t, "send", "rejected")
				b.wait(t, "receive", "rejected")
			} else {
				a.action(s.ID, "cancel")
				a.wait(t, "send", "cancelled")
				b.wait(t, "receive", "cancelled")
			}
			<-result
			if entries, _ := os.ReadDir(b.folder); len(entries) != 0 {
				t.Fatal("unexpected files", entries)
			}
		})
	}
}

type slowReader struct{ ctx context.Context }

func (s slowReader) Read(p []byte) (int, error) {
	select {
	case <-s.ctx.Done():
		return 0, s.ctx.Err()
	case <-time.After(4 * time.Millisecond):
		return len(p), nil
	}
}
func TestProgressAndCancel(t *testing.T) {
	for _, side := range []string{"send", "receive"} {
		t.Run(side, func(t *testing.T) {
			a, b := pair(t)
			result := a.begin(t, b, []fileInfo{{"large.bin", 32 << 20}}, slowReader{t.Context()})
			req := b.wait(t, "receive", "pending")
			b.action(req.ID, "accept")
			b.wait(t, "receive", "running")
			time.Sleep(600 * time.Millisecond)
			for _, n := range []*testNode{a, b} {
				x := n.snapshot().Jobs[0]
				if x.Done <= 0 || x.Done >= x.Total || x.Speed <= 0 {
					t.Fatal("missing live statistics", x)
				}
			}
			x, y := a, b
			if side == "receive" {
				x, y = y, x
			}
			x.action(x.snapshot().Jobs[0].ID, "cancel")
			x.wait(t, side, "cancelled")
			y.wait(t, y.snapshot().Jobs[0].Direction, "failed")
			select {
			case <-result:
			case <-time.After(3 * time.Second):
				t.Fatal("cancel stalled")
			}
			b.stop()
			b.workers.Wait()
			if entries, _ := os.ReadDir(b.folder); len(entries) != 0 {
				t.Fatal("leftover partial files", entries)
			}
		})
	}
}
func TestChecksumAndFilenames(t *testing.T) {
	for input, want := range map[string]string{"../逃出.txt": "逃出.txt", `D:\folder\NUL.txt`: "_NUL.txt", "x:y?.txt": "x_y_.txt", "..": "未命名文件", "COM1": "_COM1", "中文 💾.jpg": "中文 💾.jpg"} {
		if name := safeName(input); name != want {
			t.Errorf("%q => %q, want %q", input, name, want)
		}
	}
	a, b := pair(t)
	c, err := a.dial(t.Context(), formatAddr("127.0.0.1", b.port), b.id)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := writeFrame(c, request{Greeting: a.identity(), Type: "offer", Files: []fileInfo{{"test.txt", 3}}}); err != nil {
		t.Fatal(err)
	}
	req := b.wait(t, "receive", "pending")
	b.action(req.ID, "accept")
	var r reply
	if readFrame(c, &r) != nil || r.State != "ready" {
		t.Fatal("unexpected reply", r)
	}
	c.Write(make([]byte, 3+32))
	got := b.wait(t, "receive", "failed")
	if !strings.Contains(got.Message, "校验失败") {
		t.Fatal(got)
	}
	if entries, _ := os.ReadDir(b.folder); len(entries) != 0 {
		t.Fatal("corrupted file stored")
	}
}
func TestLocalUI(t *testing.T) {
	n := startNode(t, "电脑")
	res, err := n.server.Client().Post(n.server.URL+"/api/state", "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatal("missing token should not grant access")
	}
	if _, err := n.addPeer(t.Context(), formatAddr("127.0.0.1", n.port), ""); err == nil {
		t.Fatal("cannot add self")
	}
	if _, _, err := parseAddr("example.com"); err == nil {
		t.Fatal("expected IPv4 address")
	}
}
