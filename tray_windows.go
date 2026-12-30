package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// NOTIFYICONDATAW, with the default shell callback convention.
type notifyIcon struct {
	size                uint32
	hwnd                uintptr
	id, flags, callback uint32
	icon                uintptr
	tip                 [128]uint16
	state, mask         uint32
	info                [256]uint16
	version             uint32
	heading             [64]uint16
	infoFlags           uint32
	guid                windows.GUID
	balloon             uintptr
}

const (
	trayEvent    = 0x8000 + 21
	trayCommand  = 0x8000 + 22
	wmSize       = 0x0005
	wmDestroy    = 0x0002
	wmClose      = 0x0010
	wmSysCommand = 0x0112
	scMinimize   = 0xf020
	leftUp       = 0x0202
	rightUp      = 0x0205
)

var (
	user              = windows.NewLazySystemDLL("user32.dll")
	controls          = windows.NewLazySystemDLL("comctl32.dll")
	notify            = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
	postWindowMessage = user.NewProc("PostMessageW")
	showWin           = user.NewProc("ShowWindow")
	foreground        = user.NewProc("SetForegroundWindow")
	defaultSubclass   = controls.NewProc("DefSubclassProc")
)

type winTray struct {
	app              *app
	data             notifyIcon
	taskbar, handler uintptr
	hidden           bool
}

func (t *winTray) install() bool {
	ptr := uintptr(unsafe.Pointer(&t.data))
	ok, _, _ := notify.Call(0, ptr) // NIM_ADD
	if ok == 0 {
		ok, _, _ = notify.Call(1, ptr) // NIM_MODIFY after a taskbar refresh
	}
	t.app.trayReady.Store(ok != 0)
	return ok != 0
}

func (t *winTray) remove() {
	if t.app.trayReady.Swap(false) {
		notify.Call(2, uintptr(unsafe.Pointer(&t.data)))
	}
}

func (t *winTray) restore() {
	t.hidden = false
	hwnd := t.data.hwnd
	cmd := uintptr(windows.SW_SHOW)
	if minimized, _, _ := user.NewProc("IsIconic").Call(hwnd); minimized != 0 {
		cmd = windows.SW_RESTORE
	}
	showWin.Call(hwnd, cmd)
	foreground.Call(hwnd)
}

func (t *winTray) minimize() {
	if !t.hidden && t.app.trayReady.Load() {
		t.hidden = true
		showWin.Call(t.data.hwnd, windows.SW_HIDE)
	}
}

func (t *winTray) popup() {
	menu, _, _ := user.NewProc("CreatePopupMenu").Call()
	if menu == 0 {
		t.restore()
		return
	}
	defer user.NewProc("DestroyMenu").Call(menu)
	for i, label := range []string{"显示轻传", "退出轻传"} {
		text, _ := windows.UTF16PtrFromString(label)
		user.NewProc("AppendMenuW").Call(menu, 0, uintptr(i+1), uintptr(unsafe.Pointer(text)))
	}
	var point struct{ x, y int32 }
	user.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&point)))
	hwnd := t.data.hwnd
	foreground.Call(hwnd)
	// TPM_RETURNCMD | TPM_RIGHTBUTTON
	cmd, _, _ := user.NewProc("TrackPopupMenu").Call(menu, 0x102, uintptr(point.x), uintptr(point.y), 0, hwnd, 0)
	postWindowMessage.Call(hwnd, 0, 0, 0)
	switch cmd {
	case 1:
		t.restore()
	case 2:
		postWindowMessage.Call(hwnd, wmClose, 0, 0)
	}
}

func (t *winTray) proc(hwnd, msg, wp, lp, id, ref uintptr) uintptr {
	switch {
	case msg == trayEvent:
		switch lp {
		case leftUp:
			t.restore()
		case rightUp:
			t.popup()
		}
		return 0
	case msg == trayCommand:
		if wp == 1 {
			t.restore()
		} else {
			t.minimize()
		}
		return 0
	case msg == wmSysCommand && wp&0xfff0 == scMinimize && t.app.trayReady.Load():
		t.minimize()
		return 0
	case msg == wmSize && wp == 1 && t.app.trayReady.Load():
		t.minimize()
		return 0
	case msg == t.taskbar && t.taskbar != 0:
		if !t.install() && t.hidden {
			t.restore()
		}
		return 0
	case msg == wmDestroy:
		t.remove()
	}
	r, _, _ := defaultSubclass.Call(hwnd, msg, wp, lp)
	return r
}

func attachTray(hwnd uintptr, a *app, background bool) func() {
	t := &winTray{app: a}
	var module windows.Handle
	windows.GetModuleHandleEx(0, nil, &module)
	icon, _, _ := user.NewProc("LoadIconW").Call(uintptr(module), 1)
	if icon == 0 {
		icon, _, _ = user.NewProc("LoadIconW").Call(0, 32512)
	}
	t.data = notifyIcon{size: uint32(unsafe.Sizeof(notifyIcon{})), hwnd: hwnd, id: 1, flags: 7, callback: trayEvent, icon: icon}
	tip, _ := windows.UTF16FromString(title)
	copy(t.data.tip[:], tip)
	name, _ := windows.UTF16PtrFromString("TaskbarCreated")
	t.taskbar, _, _ = user.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(name)))
	t.handler = windows.NewCallback(t.proc)
	ok, _, _ := controls.NewProc("SetWindowSubclass").Call(hwnd, t.handler, 1, 0)
	if ok == 0 {
		a.watchWindow(func(show bool) {
			if show {
				showWin.Call(hwnd, windows.SW_RESTORE)
				foreground.Call(hwnd)
			}
		})
		return func() {}
	}
	if t.install() && background {
		t.minimize()
	}
	a.watchWindow(func(show bool) {
		var value uintptr
		if show {
			value = 1
		}
		postWindowMessage.Call(hwnd, trayCommand, value, 0)
	})
	return func() {
		t.remove()
		controls.NewProc("RemoveWindowSubclass").Call(hwnd, t.handler, 1)
	}
}
