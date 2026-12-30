package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDriveForms(t *testing.T) {
	for input, want := range map[string]string{
		"d:": "D:\\", "D:\\": "D:\\", "e:/": "E:\\", "d://": "D:\\",
		"D": "", "1:": "", "E:tmp": "", "D:/sub/..": "", "E:/sub": "",
		"\\\\server\\folder": "", "//?/E:/": "",
	} {
		if got := driveRoot(input); got != want {
			t.Errorf("driveRoot(%q) = %q, want %q", input, got, want)
		}
	}
}

// This integration test uses disposable D: and E: volumes only.
func TestWholeDrivePair(t *testing.T) {
	if os.Getenv("LANBEAM_TEST_DRIVES") != "1" {
		t.Skip("requires isolated test drives")
	}
	drives := availableDrives()
	if !slices.Contains(drives, "D:\\") || !slices.Contains(drives, "E:\\") {
		t.Fatal("missing drive choices", drives)
	}
	a, b := pair(t)
	roots, err := a.makeGrants([]string{"d:", "D:\\", "E:/"})
	if err != nil || len(roots) != 2 {
		t.Fatal("drive normalization", roots, err)
	}
	authorizePair(t, a, b, connect(t, a, b), []string{"d:", "E:/"}, []string{b.folder})
	p := connect(t, b, a)
	list, err := b.remoteFolders(t.Context(), p, nil)
	if err != nil || len(list.Roots) != 2 || list.Roots[0].Name != "D:" || list.Roots[1].Name != "E:" {
		t.Fatal("drive list", list, err)
	}
	sub, err := os.MkdirTemp("E:\\", "LanBeamTest-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(sub)
	for i, dir := range []string{"D:\\", sub} {
		target := &destination{Root: list.Roots[i].ID}
		folders, err := b.remoteFolders(t.Context(), p, target)
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			target.Path = filepath.Base(dir)
			if !slices.Contains(folders.Dirs, target.Path) {
				t.Fatal("missing directory", folders)
			}
		}
		name := "LanBeamTest-" + randomID() + ".txt"
		awaitUpload(t, b.upload(t, a, []fileInfo{{name, 4}}, strings.NewReader("test"), target, nil))
		defer os.Remove(filepath.Join(dir, name))
		assertBytes(t, dir, name, []byte("test"))
	}
	if err := a.editAccess(b.id, []string{"C:"}, false); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Dir(a.config)
	target := destination{Root: a.snapshot().Trusted[b.id].Roots[0].ID, Path: filepath.ToSlash(cfg[3:])}
	if folder, err := a.openDestination(b.id, target); err == nil {
		folder.Close()
		t.Fatal("private configuration visible")
	}
}
