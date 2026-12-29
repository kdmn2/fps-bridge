//go:build linux

package gamepad

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Gamepads are read through the Linux joystick interface (/dev/input/js*), which needs no
// libraries. In Steam's Game Mode, Steam Input hands the game a virtual Xbox controller (vendor
// 28de); when one is present only it is read, so the physical controller does not count twice.
// Otherwise the devices Steam asks games to ignore (SDL_GAMECONTROLLER_IGNORE_DEVICES) are skipped.
// The layout is the Xbox one Steam and xpad use: buttons A=0 B=1 X=2 Y=3 LB=4 RB=5 Back=6 Start=7,
// axes left stick 0/1, D-pad 6/7.

const (
	jsButton = 0x01
	jsAxis   = 0x02
	jsInit   = 0x80
)

// Watch sends controller actions to out until the program ends. Devices that come and go
// are picked up every few seconds.
func Watch(out chan<- Action) {
	open := map[string]*os.File{}
	for {
		picked := pickGamepads()
		// Steam's controller may appear after the real one was opened (its virtual one goes away for a
		// moment when package gyro changes the controls): two would count every press twice.
		for dev, f := range open {
			if !slices.Contains(picked, dev) {
				f.Close() // readGamepad ends, and takes it off the list
			}
		}
		for _, dev := range picked {
			if open[dev] != nil {
				continue
			}
			f, err := os.Open(dev)
			if err != nil {
				continue
			}
			open[dev] = f
			go func(dev string, f *os.File) {
				readGamepad(f, out)
				f.Close()
				openMu <- func() { delete(open, dev) }
			}(dev, f)
		}
		deadline := time.After(3 * time.Second)
	wait:
		for {
			select {
			case fn := <-openMu:
				fn()
			case <-deadline:
				break wait
			}
		}
	}
}

var openMu = make(chan func(), 8)

// pickGamepads lists the joystick devices to read.
func pickGamepads() []string {
	devs, _ := filepath.Glob("/dev/input/js*")
	ignore := ignoredDevices(os.Getenv("SDL_GAMECONTROLLER_IGNORE_DEVICES"))
	var steam, others []string
	for _, d := range devs {
		vid, pid := deviceID(filepath.Base(d))
		switch {
		case vid == "28de":
			steam = append(steam, d)
		case ignore[vid+"/"+pid]:
		default:
			others = append(others, d)
		}
	}
	if len(steam) > 0 {
		return steam
	}
	return others
}

// deviceID reads a joystick's USB vendor and product ids (lower-case hex), "" if unknown.
func deviceID(js string) (vid, pid string) {
	base := filepath.Join("/sys/class/input", js, "device", "id")
	v, _ := os.ReadFile(filepath.Join(base, "vendor"))
	p, _ := os.ReadFile(filepath.Join(base, "product"))
	return strings.ToLower(strings.TrimSpace(string(v))), strings.ToLower(strings.TrimSpace(string(p)))
}

// ignoredDevices parses SDL's list "0xVVVV/0xPPPP,..." into "vvvv/pppp" keys.
func ignoredDevices(s string) map[string]bool {
	out := map[string]bool{}
	for _, item := range strings.Split(s, ",") {
		v, p, ok := strings.Cut(strings.TrimSpace(item), "/")
		if !ok {
			continue
		}
		vi, err1 := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(v), "0x"), 16, 16)
		pi, err2 := strconv.ParseUint(strings.TrimPrefix(strings.ToLower(p), "0x"), 16, 16)
		if err1 == nil && err2 == nil {
			out[fmt.Sprintf("%04x/%04x", vi, pi)] = true
		}
	}
	return out
}

// readGamepad turns one device's events into actions until it fails (the device went away).
// A held direction repeats after 400 ms, every 120 ms.
func readGamepad(f *os.File, out chan<- Action) {
	events := make(chan [8]byte)
	go func() {
		defer close(events)
		var b [8]byte
		for {
			if _, err := f.Read(b[:]); err != nil {
				return
			}
			events <- b
		}
	}()
	var held = map[Action]bool{}
	axisDir := map[uint8]Action{} // axis -> direction it holds, -1 none
	var repeat <-chan time.Time
	var repeatAct Action
	startRepeat := func(a Action) {
		repeatAct = a
		t := time.NewTimer(400 * time.Millisecond)
		repeat = t.C
	}
	send := func(a Action) {
		if away.Load() {
			return // what is held is still followed, so nothing sticks when the window is back
		}
		select {
		case out <- a:
		default: // the window is busy; drop rather than block
		}
	}
	for {
		select {
		case b, ok := <-events:
			if !ok {
				return
			}
			value := int16(binary.LittleEndian.Uint16(b[4:6]))
			typ, num := b[6], b[7]
			if typ&jsInit != 0 {
				continue
			}
			switch typ {
			case jsButton:
				if value == 1 && captured(buttonName(num)) {
					continue
				}
				a, ok := buttonAction(num)
				if ok && value == 1 {
					send(a)
				}
			case jsAxis:
				a, ok := axisAction(num, value)
				prev, had := axisDir[num]
				if ok && (!had || prev != a) {
					axisDir[num] = a
					if captured(axisName(num, a)) {
						continue
					}
					held[a] = true
					send(a)
					if a != PrevTab && a != NextTab {
						startRepeat(a)
					}
				} else if !ok && had {
					delete(axisDir, num)
					delete(held, prev)
					if repeatAct == prev {
						repeat = nil
					}
				}
			}
		case <-repeat:
			if held[repeatAct] {
				send(repeatAct)
				t := time.NewTimer(120 * time.Millisecond)
				repeat = t.C
			} else {
				repeat = nil
			}
		}
	}
}

func buttonAction(n uint8) (Action, bool) {
	switch n {
	case 0:
		return Press, true
	case 1:
		return Back, true
	case 2:
		return Sync, true
	case 3:
		return Clear, true
	case 4:
		return PrevGame, true
	case 5:
		return NextGame, true
	case 7:
		return Menu, true
	}
	return 0, false
}

// axisAction maps the left stick (0, 1) and the D-pad (6, 7) to directions, with a dead zone.
func axisAction(n uint8, v int16) (Action, bool) {
	const dead = 16000
	switch n {
	case 0, 6:
		if v < -dead {
			return Left, true
		}
		if v > dead {
			return Right, true
		}
	case 1, 7:
		if v < -dead {
			return Up, true
		}
		if v > dead {
			return Down, true
		}
	case 2: // triggers rest at the other end
		return PrevTab, v > dead
	case 5:
		return NextTab, v > dead
	}
	return 0, false
}

// buttonName is what Yamagi Quake II calls a button, "" for one it cannot bind (Start is its
// menu).
func buttonName(n uint8) string {
	names := []string{"BTN_SOUTH", "BTN_EAST", "BTN_WEST", "BTN_NORTH", "SHOULDR_LEFT", "SHOULDR_RIGHT", "BTN_BACK", "", "BTN_GUIDE", "STICK_LEFT", "STICK_RIGHT"}
	if int(n) < len(names) {
		return names[n]
	}
	return ""
}

// axisName is buttonName for the triggers and the D-pad; the sticks cannot be bound.
func axisName(n uint8, a Action) string {
	switch {
	case n == 2:
		return "TRIG_LEFT"
	case n == 5:
		return "TRIG_RIGHT"
	case n != 6 && n != 7:
		return ""
	}
	return map[Action]string{Up: "DP_UP", Down: "DP_DOWN", Left: "DP_LEFT", Right: "DP_RIGHT"}[a]
}
