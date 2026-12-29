//go:build linux

package gamepad

import (
	"os"
	"testing"
	"time"
)

func TestGamepadMapping(t *testing.T) {
	if m := ignoredDevices("0x28DE/0x1205, 0x17ef/0x6182,bad"); !m["28de/1205"] || !m["17ef/6182"] || len(m) != 2 {
		t.Fatalf("ignored = %v", m)
	}
	if a, ok := axisAction(7, -32767); !ok || a != Up {
		t.Fatal("D-pad up")
	}
	if _, ok := axisAction(0, 3000); ok {
		t.Fatal("dead zone")
	}
	if a, ok := buttonAction(0); !ok || a != Press {
		t.Fatal("A")
	}
}

func TestCapture(t *testing.T) {
	if captured("BTN_SOUTH") {
		t.Fatal("nobody waits")
	}
	ch := make(chan string, 1)
	Capture(ch)
	defer Capture(nil)
	if !captured(buttonName(7)) || len(ch) != 0 {
		t.Fatal("Start cannot be bound, and does nothing meanwhile")
	}
	if a, ok := axisAction(5, 32767); !ok || a != NextTab || !captured(axisName(5, a)) || <-ch != "TRIG_RIGHT" {
		t.Fatal("right trigger")
	}
	if _, ok := axisAction(5, -32767); ok {
		t.Fatal("a trigger at rest")
	}
	if axisName(6, Left) != "DP_LEFT" || axisName(0, Left) != "" {
		t.Fatal("D-pad and stick")
	}
}

// Presses made for the program in front do nothing here, and what was held does not stick.
func TestAway(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan Action, 32)
	go readGamepad(r, out)
	defer w.Close()
	defer Away(false)
	button := func(n, v byte) { w.Write([]byte{0, 0, 0, 0, v, 0, jsButton, n}) }
	axis := func(n byte, v int16) { w.Write([]byte{0, 0, 0, 0, byte(v), byte(uint16(v) >> 8), jsAxis, n}) }
	next := func(want Action) {
		t.Helper()
		select {
		case a := <-out:
			if a != want {
				t.Fatalf("got %v, want %v", a, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("no %v", want)
		}
	}
	quiet := func(d time.Duration) {
		t.Helper()
		select {
		case a := <-out:
			t.Fatalf("got %v", a)
		case <-time.After(d):
		}
	}
	button(0, 1)
	next(Press)
	Away(true)
	ch := make(chan string, 1)
	Capture(ch)
	defer Capture(nil)
	button(0, 1)
	axis(7, 32767) // held, so it would repeat
	quiet(700 * time.Millisecond)
	if len(ch) != 0 {
		t.Fatal("a key was bound from another game")
	}
	Capture(nil)
	axis(7, 0)
	time.Sleep(50 * time.Millisecond)
	Away(false)
	quiet(600 * time.Millisecond)
	button(1, 1)
	next(Back)
}
