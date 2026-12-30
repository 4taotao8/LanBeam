package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestHomeGrant(t *testing.T) {
	// Model the standard Ubuntu layout, without touching the real home.
	home := t.TempDir()
	t.Setenv("HOME", home)
	config := filepath.Join(home, ".config")
	t.Setenv("XDG_CONFIG_HOME", config)
	sender := startNode(t, "笔记本")
	t.Run("pair", func(t *testing.T) {
		receiver := nodeAt(t, "台式机", config)
		authorize(t, sender, receiver, home)
		if err := receiver.editAccess(sender.id, []string{"~", "~/", home + "/"}, false); err != nil {
			t.Fatal(err)
		}
		if roots := receiver.snapshot().Trusted[sender.id].Roots; len(roots) != 1 || roots[0].Path != home {
			t.Fatal("home not deduplicated", roots)
		}
		for _, path := range []string{"/", ".", filepath.Dir(home), config, filepath.Dir(receiver.config)} {
			if _, err := receiver.makeGrants([]string{path}); err == nil {
				t.Fatal("unexpected grant", path)
			}
		}
	})

	receiver := nodeAt(t, "台式机", config)
	for _, name := range []string{"文档/项目", ".hidden"} {
		if err := os.MkdirAll(filepath.Join(home, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	p := connect(t, sender, receiver)
	list, err := sender.remoteFolders(t.Context(), p, nil)
	if err != nil || len(list.Roots) != 1 || list.Roots[0].Name != "主目录" {
		t.Fatal("home after restart", list, err)
	}
	target := destination{Root: list.Roots[0].ID}
	list, err = sender.remoteFolders(t.Context(), p, &target)
	if err != nil || !slices.Equal(list.Dirs, []string{"文档"}) {
		t.Fatal("unexpected home listing", list, err)
	}
	for _, path := range []string{"", "文档/项目"} {
		target.Path = path
		awaitUpload(t, sender.upload(t, receiver, []fileInfo{{"内容.txt", 5}}, strings.NewReader("hello"), &target, nil))
		assertBytes(t, filepath.Join(home, path), "内容.txt", []byte("hello"))
	}
	for _, path := range []string{".hidden", ".config/LanBeam", "../outside"} {
		target.Path = path
		if _, err := sender.remoteFolders(t.Context(), p, &target); err == nil {
			t.Fatal("unexpected home access", path)
		}
	}
	target.Path = ""
	awaitUpload(t, sender.upload(t, receiver, []fileInfo{{".hidden-file", 4}}, strings.NewReader("test"), &target, nil))
	if _, err := os.Stat(filepath.Join(home, ".hidden-file")); !os.IsNotExist(err) {
		t.Fatal("wrote a hidden file to the top of home", err)
	}
	if err := receiver.editAccess(sender.id, []string{filepath.Join(home, "文档")}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := sender.remoteFolders(t.Context(), p, &target); err == nil {
		t.Fatal("previous home grant still valid")
	}
}
