package main

import (
	"os"
	"strings"
	"testing"
)

func TestLoginSwitch(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	a := startNode(t, "测试电脑")
	prefs := a.snapshot().preferences
	path, err := startupPath()
	if err != nil {
		t.Fatal(err)
	}
	check := func(expected bool) {
		t.Helper()
		if on, e := startupEnabled(); e != nil || on != expected {
			t.Fatal(on, e)
		}
	}
	check(false)
	on := true
	if err := a.saveSettings(preferences{}, &on); err == nil {
		t.Fatal("invalid settings")
	}
	check(false)
	if err := a.saveSettings(prefs, &on); err != nil {
		t.Fatal(err)
	}
	check(true)
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), " --autostart\n") {
		t.Fatal("missing login command", err)
	}
	if err := a.savePrefs(prefs); err != nil {
		t.Fatal(err)
	}
	check(true)
	off := false
	if err := a.saveSettings(prefs, &off); err != nil {
		t.Fatal(err)
	}
	check(false)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("stale entry")
	}
	special, err := desktopEntry("/opt/轻传 test/100% LanBeam")
	if err != nil || !strings.Contains(string(special), `Exec="/opt/轻传 test/100%% LanBeam" --autostart`) {
		t.Fatal("quoting", err)
	}
	if _, err = desktopEntry("/tmp/app\nextra"); err == nil {
		t.Fatal("accepted newline")
	}
}
