package main

import (
	"errors"
	"os"
	"unicode/utf16"

	"golang.org/x/sys/windows/registry"
)

// Use the signed-in user's normal Startup Apps registration, never HKLM.
const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`
const runName = "LanBeam"

func startupEnabled() (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer key.Close()
	value, _, err := key.GetStringValue(runName)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return value != "", err
}

func setStartup(enable bool) error {
	if !enable {
		key, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer key.Close()
		err = key.DeleteValue(runName)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := `"` + exe + `" --autostart`
	if len(utf16.Encode([]rune(cmd))) >= 260 {
		return errors.New("程序路径太长，请将轻传移到较短的路径后重试")
	}
	key, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetStringValue(runName, cmd)
}
