package main

import (
	"context"
	"os"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestWindowsTray(t *testing.T) {
	if os.Getenv("LANBEAM_TEST_TRAY") != "1" {
		t.Skip("requires an interactive Windows desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a := &app{ctx: ctx, window: make(chan bool, 2)}
	class, _ := windows.UTF16PtrFromString("STATIC")
	caption, _ := windows.UTF16PtrFromString(title)
	wnd, _, e := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(caption)), 0x10cf0000, 50, 50, 520, 420, 0, 0, 0, 0)
	if wnd == 0 {
		t.Fatal("window", e)
	}
	defer user.NewProc("DestroyWindow").Call(wnd)
	detach := attachTray(wnd, a, true)
	defer detach()
	if !a.trayReady.Load() {
		t.Fatal("no notification icon")
	}
	visible := func(want bool) {
		t.Helper()
		v, _, _ := user.NewProc("IsWindowVisible").Call(wnd)
		if (v != 0) != want {
			t.Fatal("visibility", v, want)
		}
	}
	visible(false)
	msg := user.NewProc("SendMessageW")
	msg.Call(wnd, trayEvent, 1, leftUp)
	visible(true)
	msg.Call(wnd, wmSysCommand, scMinimize, 0)
	visible(false)
	msg.Call(wnd, trayCommand, 1, 0)
	visible(true)
	msg.Call(wnd, trayCommand, 0, 0)
	visible(false)
	msg.Call(wnd, wmClose, 0, 0)
	if a.trayReady.Load() {
		t.Fatal("icon left behind")
	}
}
