package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	webview "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

func runWindow(url string, ctx context.Context, a *app, background bool) bool {
	windows.SetDefaultDllDirectories(windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if version, err := webviewloader.GetInstalledVersion(); err != nil || version == "" {
		return false
	}
	dir, _ := os.UserCacheDir()
	user32 := windows.NewLazySystemDLL("user32.dll")
	screen := user32.NewProc("GetSystemMetrics")
	sw, _, _ := screen.Call(0)
	sh, _, _ := screen.Call(1)
	opts := webview.WindowOptions{Title: title, Width: min(1080, uint(sw)*95/100), Height: min(780, uint(sh)*90/100), IconId: 1, Center: true}
	w := webview.NewWithOptions(webview.WebViewOptions{AutoFocus: true, WindowOptions: opts, DataPath: filepath.Join(dir, "LanBeam", "WebView")})
	if w == nil {
		return false
	}
	defer w.Destroy()
	detach := attachTray(uintptr(w.Window()), a, background)
	defer detach()
	w.SetSize(680, 490, webview.HintMin)
	w.Navigate(url)
	defer context.AfterFunc(ctx, func() { w.Dispatch(w.Terminate) })()
	w.Run()
	return true
}
func downloadFolder() string {
	if d, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, 0); err == nil {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Downloads")
}
func openPath(path string) error {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, p, nil, nil, windows.SW_SHOWNORMAL)
}
func chooseFolder() (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err == nil {
		defer windows.CoUninitialize()
	}
	var display, path [windows.MAX_PATH]uint16
	title, _ := windows.UTF16PtrFromString("选择接收文件夹")
	bi := struct {
		Owner, Root     uintptr
		Display, Title  *uint16
		Flags           uint32
		Callback, Param uintptr
		Image           int32
	}{Display: &display[0], Title: title, Flags: 0x0041}
	shell := windows.NewLazySystemDLL("shell32.dll")
	pidl, _, _ := shell.NewProc("SHBrowseForFolderW").Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return "", nil
	}
	defer shell.NewProc("ILFree").Call(pidl)
	ok, _, _ := shell.NewProc("SHGetPathFromIDListW").Call(pidl, uintptr(unsafe.Pointer(&path[0])))
	if ok == 0 {
		return "", errors.New("请选取本机文件夹")
	}
	return windows.UTF16ToString(path[:]), nil
}
func renameNew(src, dst string) error {
	s, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	d, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	return windows.MoveFile(s, d)
}
func showError(msg string) {
	m, _ := windows.UTF16PtrFromString(msg)
	t, _ := windows.UTF16PtrFromString(title)
	windows.MessageBox(0, m, t, windows.MB_OK|windows.MB_ICONERROR)
}

func isLink(s os.FileInfo) bool {
	if s.Mode()&os.ModeSymlink != 0 {
		return true
	}
	data, ok := s.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func publish(root *os.Root, from, to string) error {
	return renameNew(filepath.Join(root.Name(), from), filepath.Join(root.Name(), to))
}

func lockWindow(f *os.File) (bool, error) {
	// Lock a byte beyond the activation payload, which remains readable.
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{Offset: 512})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return err == nil, err
}
