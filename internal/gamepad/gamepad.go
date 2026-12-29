// Package gamepad reads game controllers for the window's navigation.
package gamepad

import "sync/atomic"

// Action is one controller command.
type Action int

const (
	Up Action = iota
	Down
	Left
	Right
	Press    // A
	Back     // B
	PrevGame // LB
	NextGame // RB
	Sync     // X
	Menu     // Start
	Clear    // Y
	PrevTab  // LT
	NextTab  // RT
)

// capture is where button presses go, by the name Yamagi Quake II gives them, while the window
// waits for one to bind; nil for the normal actions.
var capture atomic.Pointer[chan string]

// Capture sends the next button presses to out instead of turning them into actions, until it is
// called with nil.
func Capture(out chan string) {
	if out == nil {
		capture.Store(nil)
		return
	}
	capture.Store(&out)
}

// away is set while another program is in front.
var away atomic.Bool

// Away stops everything the controllers do here while another program is in front: they are read
// straight from the kernel, which sends every press to everybody.
func Away(on bool) { away.Store(on) }

// captured hands a press to the window that waits for one.
func captured(name string) bool {
	c := capture.Load()
	if c == nil || away.Load() {
		return false
	}
	if name != "" {
		select {
		case *c <- name:
		default:
		}
	}
	return true
}
