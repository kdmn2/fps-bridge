//go:build linux

package gui

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"fps-bridge/internal/config"
	"fps-bridge/internal/gamepad"
)

func TestReadFolder(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"b", "A", ".steam"} {
		os.Mkdir(filepath.Join(dir, d), 0o755)
	}
	os.WriteFile(filepath.Join(dir, "DUKE3D.GRP"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "eduke32"), nil, 0o755)
	os.WriteFile(filepath.Join(dir, "New.AppImage"), nil, 0o644)
	os.Symlink(filepath.Join(dir, "b"), filepath.Join(dir, "link"))
	os.Symlink("/nowhere", filepath.Join(dir, "lost"))
	list := func(hidden bool, files func(string, os.FileMode) bool) string {
		items, names, err := readFolder(dir, hidden, files)
		if err != nil || len(names) != 3 {
			t.Fatalf("%v %v", names, err)
		}
		var s []string
		for _, it := range items {
			s = append(s, it.name)
		}
		return strings.Join(s, " ")
	}
	if got := list(false, nil); got != "A b link" {
		t.Error(got)
	}
	if got := list(true, program); got != ".steam A b link eduke32 New.AppImage" {
		t.Error(got)
	}
	if got := list(false, func(name string, _ os.FileMode) bool { return strings.HasSuffix(strings.ToLower(name), ".grp") }); got != "A b link DUKE3D.GRP" {
		t.Error(got)
	}
}

func TestStartDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.MkdirAll(filepath.Join(home, "saves"), 0o755)
	os.WriteFile(filepath.Join(home, "saves", "file"), nil, 0o644)
	for in, want := range map[string]string{"": home, "~": home, "rubbish": home, "~/saves/<package>/<port>": home + "/saves",
		home + "/saves/file": home + "/saves", home + "/saves/": home + "/saves", "/no/such": home} {
		if got := startDir(in); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
}

// Every path field's browser, used with the controller alone.
func TestBrowseWithTheController(t *testing.T) {
	c, _ := fuzzDevice(t)
	home := os.Getenv("HOME")
	duke := filepath.Join(home, "games", "duke")
	os.MkdirAll(duke, 0o755)
	os.WriteFile(filepath.Join(duke, "duke3d.grp"), nil, 0o644)
	u := newUI(c)
	var router input.Router
	var ops op.Ops
	now := time.Now()
	size := image.Pt(1280, 800)
	frame := func(as ...gamepad.Action) {
		for _, a := range as {
			u.pads <- a
		}
		for range 3 {
			ops.Reset()
			now = now.Add(time.Second)
			u.draw(layout.Context{Ops: &ops, Now: now, Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}, size, 1)
			router.Frame(&ops)
		}
	}
	wait := func(dir string) {
		t.Helper()
		for range 300 {
			if frame(); u.browsing != nil && !u.browsing.busy && u.browsing.dir == dir {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatalf("not in %s: %+v", dir, u.browsing)
	}
	to := func(name string) { // the row with this name
		t.Helper()
		for i, it := range u.browsing.items {
			if it.name == name {
				for u.nav.cur.index < i+u.browsing.up() {
					frame(gamepad.Down)
				}
				for u.nav.cur.index > i+u.browsing.up() {
					frame(gamepad.Up)
				}
				return
			}
		}
		t.Fatalf("no %s in %v", name, u.browsing.items)
	}
	u.open(screenGames)
	u.showPort(config.GameBuild, "")
	frame()
	ed := u.gameSet(config.GameBuild).data["duke3d"]
	u.focusOn(t, frame, ed)
	frame(gamepad.Right) // from the field to its button
	at := u.nav.cur
	frame(gamepad.Press)
	wait(home)
	to("games")
	frame(gamepad.Press)
	wait(filepath.Join(home, "games"))
	if u.browsing.good || !strings.Contains(u.browsing.note, "No DUKE3D.GRP") {
		t.Errorf("%+v", u.browsing.note)
	}
	to("duke")
	frame(gamepad.Press)
	wait(duke)
	if !u.browsing.good {
		t.Errorf("%+v", u.browsing.note)
	}
	frame(gamepad.Clear) // up, with the focus on the folder it came from
	wait(filepath.Join(home, "games"))
	if it := u.browsing.items[u.nav.cur.index-1]; it.name != "duke" {
		t.Errorf("on %s", it.name)
	}
	frame(gamepad.Press)
	wait(duke)
	frame(gamepad.Sync)
	if u.browsing != nil || ed.Text() != duke || u.nav.cur != at {
		t.Errorf("%q, focus %v, was %v", ed.Text(), u.nav.cur, at)
	}
	if got := c.Config().For(config.GameBuild).DataDirs["duke3d"]; got != duke {
		t.Errorf("stored %q", got)
	}
	// B changes nothing.
	frame(gamepad.Press)
	wait(duke)
	frame(gamepad.Clear)
	wait(filepath.Join(home, "games"))
	frame(gamepad.Back)
	if u.browsing != nil || ed.Text() != duke || u.screen != screenGames {
		t.Errorf("%q, screen %d", ed.Text(), u.screen)
	}
	// A program is added as soon as it is chosen.
	raze := filepath.Join(home, "games", "raze")
	os.WriteFile(raze, []byte("#!/bin/sh\n"), 0o755)
	u.focusOn(t, frame, &u.gameSet(config.GameBuild).addPath)
	frame(gamepad.Right)
	frame(gamepad.Press)
	wait(home)
	to("games")
	frame(gamepad.Press)
	wait(filepath.Join(home, "games"))
	to("raze")
	frame(gamepad.Press)
	found := false
	for _, p := range c.Config().For(config.GameBuild).Ports {
		found = found || p.Path == raze
	}
	if !found || u.browsing != nil {
		t.Errorf("not added: %s", u.setStatus)
	}
}

// focusOn walks down the page to the field ed.
func (u *ui) focusOn(t *testing.T, frame func(...gamepad.Action), ed *widget.Editor) {
	t.Helper()
	u.wantFocus(zBody, 0)
	frame()
	for range 80 {
		for _, e := range u.nav.entries {
			if e.ed == ed && e.zone == u.nav.cur.zone && e.index == u.nav.cur.index {
				return
			}
		}
		frame(gamepad.Down)
	}
	t.Fatal("the field is never reached")
}
