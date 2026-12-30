package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// Only a drive explicitly chosen as such grants the entire volume. A path
// such as D:\folder\.. must not accidentally turn into a drive grant.
func driveRoot(path string) string {
	if len(path) < 2 || path[1] != ':' || strings.Trim(path[2:], "/\\") != "" {
		return ""
	}
	letter := path[0]
	if letter >= 'a' && letter <= 'z' {
		letter -= 'a' - 'A'
	}
	if letter < 'A' || letter > 'Z' {
		return ""
	}
	return string(letter) + ":\\"
}

func localVolume(path string) bool {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false
	}
	switch windows.GetDriveType(p) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK:
		return true
	}
	return false
}
func availableDrives() []string {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil
	}
	var result []string
	for i := 0; i < 26; i++ {
		if mask&(1<<i) == 0 {
			continue
		}
		path := string(rune('A'+i)) + ":\\"
		if localVolume(path) {
			result = append(result, path)
		}
	}
	return result
}

// The drive root need not itself be writable for a writable subfolder to
// be useful. The receiver still uses its normal user permissions on write.
func driveVolume(path string) (string, error) {
	if !localVolume(path) {
		return "", errors.New("请选择本机可用的盘符")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return "", fmt.Errorf("无法打开 %s，请检查磁盘和访问权限", path)
	}
	root.Close()
	ptr, _ := windows.UTF16PtrFromString(path)
	var guid [64]uint16
	if windows.GetVolumeNameForVolumeMountPoint(ptr, &guid[0], uint32(len(guid))) == nil {
		return windows.UTF16ToString(guid[:]), nil
	}
	var serial uint32
	if windows.GetVolumeInformation(ptr, nil, 0, &serial, nil, nil, nil, 0) == nil {
		return fmt.Sprintf("%08x", serial), nil
	}
	return "", nil
}

func systemEntry(info os.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&(windows.FILE_ATTRIBUTE_HIDDEN|windows.FILE_ATTRIBUTE_SYSTEM) != 0
}
