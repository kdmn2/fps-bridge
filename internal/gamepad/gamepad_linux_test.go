//go:build linux

package gamepad

import "testing"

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
