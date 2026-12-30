package main

import (
	"errors"
	"os"
)

func driveRoot(string) string   { return "" }
func availableDrives() []string { return nil }
func driveVolume(string) (string, error) {
	return "", errors.New("仅支持在 Windows 上选择盘符")
}

func systemEntry(os.FileInfo) bool { return false }
