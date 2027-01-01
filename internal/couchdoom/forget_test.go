package couchdoom

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestForget(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) { os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644) }
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(dir, name)); return string(b) }
	const ini = `; CouchDoom settings.
[launcher]
path = /lib/launchers/uzdoom.json

[added_launchers]
; One source|path per line.
items =
    doomrunner|/lib/launchers/doom-bridge.json
    doomrunner|/home/me/mine/options.json
    doomrunner|/lib/launchers/uzdoom.json
    doomrunner|/lib/launchers-mine/a.json

[history]
items =
    doomrunner|/lib/launchers/uzdoom.json
`
	write("settings.ini", ini)
	write("descriptions.json", `{"Mine.wad":{"title":"Keep"},"R1.wad":{"title":"gone"}}`)
	for range 2 {
		if err := Forget(dir, "/lib/launchers", []string{"r1.WAD", "never.wad"}); err != nil {
			t.Fatal(err)
		}
	}
	want := strings.Replace(ini, "    doomrunner|/lib/launchers/doom-bridge.json\n", "", 1)
	want = strings.Replace(want, "    doomrunner|/lib/launchers/uzdoom.json\n    doomrunner|/lib/launchers-mine", "    doomrunner|/lib/launchers-mine", 1)
	if got := read("settings.ini"); got != want {
		t.Errorf("settings:\n%s", got)
	}
	if read("settings.ini.bridge-bak") != ini {
		t.Error("no copy of the settings as they were")
	}
	if got := read("descriptions.json"); !strings.Contains(got, "Keep") || strings.Contains(got, "gone") {
		t.Errorf("descriptions: %s", got)
	}
	// The only entry can be on the line of the key; what cannot be read is left alone.
	if got := withoutLaunchers("[added_launchers]\r\nitems = doomrunner|/l/a.json\r\n", "/l"); strings.Contains(got, "a.json") || !strings.Contains(got, "items") {
		t.Errorf("%q", got)
	}
	write("descriptions.json", "{broken")
	if err := Forget(dir, "/lib/launchers", []string{"x"}); err == nil || read("descriptions.json") != "{broken" {
		t.Errorf("unreadable: %v", err)
	}
	if err := Forget(filepath.Join(dir, "nowhere"), "/l", []string{"x"}); err != nil {
		t.Error(err)
	}
}

func TestStateDir(t *testing.T) {
	home := t.TempDir()
	if got := StateDir(home, nil); got != "" {
		t.Error(got)
	}
	shared := filepath.Join(home, ".local/share/couch-doom/state")
	os.MkdirAll(shared, 0o755)
	if got := StateDir(home, nil); got != shared {
		t.Error(got)
	}
	exe := filepath.Join(home, "Documents/doom/CouchDoom/CouchDoom")
	os.MkdirAll(filepath.Dir(exe), 0o755)
	os.WriteFile(exe, []byte("x"), 0o755)
	if got := StateDir(home, nil); got != filepath.Join(filepath.Dir(exe), "state") {
		t.Error(got)
	}
}
