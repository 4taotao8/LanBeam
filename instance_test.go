package main

import (
	"net/http"
	"testing"
	"time"
)

func TestRelaunch(t *testing.T) {
	node := startNode(t, "本机")
	dir := t.TempDir()
	lock, err := claimInstance(dir, node.ui, false)
	if err != nil || lock == nil {
		t.Fatal("first launch:", err)
	}
	defer lock.Close()
	second := newUI(nil, "127.0.0.1:2222")
	for _, bg := range []bool{true, false} {
		handle, err := claimInstance(dir, second, bg)
		if err != nil || handle != nil {
			t.Fatal("second launch:", err)
		}
		if bg {
			if len(node.window) != 0 {
				t.Fatal("login launch interrupted active session")
			}
			continue
		}
		select {
		case visible := <-node.window:
			if !visible {
				t.Fatal("expected restore")
			}
		case <-time.After(time.Second):
			t.Fatal("no restore requested")
		}
	}
	r, err := http.NewRequest("POST", node.server.URL+"/api/minimize", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("X-LanBeam", node.ui.activation)
	res, err := node.server.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Fatal("activation token gave API access")
	}
	lock.Close()
	next, err := claimInstance(dir, second, true)
	if err != nil || next == nil {
		t.Fatal("reopen after exit", err)
	}
	next.Close()
}
