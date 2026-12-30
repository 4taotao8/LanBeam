package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func startupPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "autostart", "lanbeam.desktop"), nil
}

func startupEnabled() (bool, error) {
	file, err := startupPath()
	if err != nil {
		return false, err
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var exec bool
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "Hidden=true" || line == "X-GNOME-Autostart-enabled=false" {
			return false, nil
		}
		if strings.HasPrefix(line, "Exec=") {
			exec = true
		}
	}
	return exec, nil
}

func desktopEntry(exe string) ([]byte, error) {
	if !filepath.IsAbs(exe) || strings.ContainsAny(exe, "\r\n\x00") {
		return nil, errors.New("请将轻传移动到有效的本机路径")
	}
	// Desktop entries unescape string values before interpreting Exec quotes.
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "\x60", "\\\x60", "%", "%%").Replace(exe)
	quoted = strings.ReplaceAll(quoted, `\`, `\\`)
	return []byte("[Desktop Entry]\nType=Application\nName=LanBeam\nName[zh_CN]=轻传\nExec=\"" + quoted + "\" --autostart\nTerminal=false\nX-GNOME-Autostart-enabled=true\n"), nil
}

func setStartup(enable bool) error {
	file, err := startupPath()
	if err != nil {
		return err
	}
	if !enable {
		err = os.Remove(file)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	data, err := desktopEntry(exe)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	return writePrivate(file, data, false)
}
