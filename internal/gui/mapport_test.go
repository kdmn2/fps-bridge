//go:build linux

package gui

import (
	"image"
	"os"
	"testing"
	"time"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"fps-bridge/internal/ctl"
	"fps-bridge/internal/gamepad"
)

// The port button of a map and its list, with the controller alone.
func TestChoosePortWithTheController(t *testing.T) {
	was := replaceProcess
	defer func() { replaceProcess = was }()
	replaceProcess = func(string, []string, []string) error { t.Error("started a game"); return os.ErrPermission }
	c, _ := fuzzDevice(t)
	u := newUI(c)
	var router input.Router
	var ops op.Ops
	now, size := time.Now(), image.Pt(1280, 800)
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
	u.open(screenPlay)
	u.reload()
	frame()
	u.wantFocus(zPlay, 0)
	frame()
	onPlay := u.onPortButton()
	frame(gamepad.Right)
	at := u.nav.cur
	if onPlay || !u.onPortButton() {
		t.Error("the hint for A")
	}
	if at.zone != zPlay || at.index != 1 {
		t.Fatalf("Right of Play: %+v", at)
	}
	frame(gamepad.Down)
	if u.nav.cur.zone != zPlay || u.nav.cur.index < 2 {
		t.Fatalf("Down: %+v", u.nav.cur)
	}
	frame(gamepad.Up)
	if u.nav.cur.index != 0 {
		t.Fatalf("Up lands on Play: %+v", u.nav.cur)
	}
	open := func() *portPicker {
		t.Helper()
		if frame(gamepad.Press); u.choosing == nil {
			t.Fatalf("no list: %s", u.msg)
		}
		return u.choosing
	}
	frame(gamepad.Right)
	k := open()
	usable := -1
	for i, o := range k.Ports {
		if !o.Off {
			usable = i
		}
	}
	if u.nav.cur.zone != zPorts || u.nav.cur.index != 0 || usable < 0 {
		t.Fatalf("%+v, ports %+v", u.nav.cur, k.Ports)
	}
	item := k.item
	stored := func() ctl.PortChoice {
		got, err := c.PortChoice(item.Game, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	frame(gamepad.Down)
	frame(gamepad.Back)
	if u.choosing != nil || stored().Chosen != "" || u.nav.cur != at || u.screen != screenPlay {
		t.Fatalf("B: %+v %+v", stored(), u.nav.cur)
	}
	open()
	for range usable + 1 {
		frame(gamepad.Down)
	}
	frame(gamepad.Press)
	if want := k.Ports[usable].Label; u.choosing != nil || stored().Chosen != want || u.nav.cur != at {
		t.Fatalf("chose %q, want %q, focus %+v: %s", stored().Chosen, want, u.nav.cur, u.msg)
	}
	open()
	if u.nav.cur.index != usable+1 {
		t.Errorf("opens at %d", u.nav.cur.index)
	}
	for range usable + 1 {
		frame(gamepad.Up)
	}
	frame(gamepad.Press)
	if stored().Chosen != "" {
		t.Errorf("automatic again: %+v", stored())
	}
}
