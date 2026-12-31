// Package gyro lets a source port read the gyro of a handheld's built-in controls. On SteamOS
// InputPlumber presents those controls as a Steam Deck controller, whose gyro SDL cannot read, and
// Steam hands games a virtual Xbox controller that has none. While a game that wants it runs, the
// controls are presented as a PlayStation DualSense instead.
//
// What the controls were before is written to disk first, so they can be put back even when the
// bridge itself is killed: whoever starts next (a game or the window) does it, once no game runs.
package gyro

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fps-bridge/internal/fsutil"
)

// ports are the ports known to read a gyro through SDL. Quake's were tried on a Legion Go S; of the
// Doom ports only the source and the SDL they bring were checked. Woof (16.0.0) has gyro code too,
// but no settings page. UZDoom has none.
var ports = map[string]bool{
	"Ironwail":        true, // 0.8.2: "Gyro sensor enabled at 250 Hz"
	"vkQuake":         true, // since 1.37; 1.38.0 opens the DualSense but does not mention the sensor
	"Yamagi Quake II": true, // 8.70: "Sensors enabled: Gyro at 250.00 Hz"
	"Xash3D FWGS":     true, // 0.21: "Starting gyroscope calibration at 250 data rate"
	"Nugget Doom":     true, // 6.1.0: SDL 3, not reached by SDL_DYNAMIC_API; brings 3.4.22
	"Helion":          true, // 1.0.0.0: SDL 2; brings 2.32.10
}

// Supported reports whether the port called name (its known name, whatever its file is called)
// reads a gyro when the controller has one. Flatpaks are left out: they need rights of their own to
// get at the controller itself.
func Supported(name, flatpak string) bool { return flatpak == "" && ports[name] }

const (
	dualSense = "ds5"       // InputPlumber's name for it
	usual     = "deck-uhid" // what SteamOS uses, when it is not known what was there before
	hidID     = "0000054C:00000CE6"
)

// How long things may take, and where the kernel lists HID devices. Tests change them.
var (
	Wait        = 5 * time.Second // for the DualSense to appear
	Settle      = time.Second     // for it to be ready after that
	HidrawGlob  = "/sys/class/hidraw/*/device/uevent"
	commandTime = 5 * time.Second
	// SystemSDL is where the system's SDL 2 may be: SteamOS, then others.
	SystemSDL = []string{"/usr/lib/libSDL2-2.0.so.0", "/usr/lib64/libSDL2-2.0.so.0"}
)

// ErrStopped is returned by Begin when stop was closed before the game could start.
var ErrStopped = errors.New("stopped before it started")

// record is what is needed to put the controls back.
type record struct {
	Device  string   `json:"device"`
	Name    string   `json:"name"`
	Targets []string `json:"targets"`
	// The game, once it runs: it may outlive the bridge.
	PID   int    `json:"pid,omitempty"`
	Start string `json:"start,omitempty"`
}

func recordFile(dir string) string { return filepath.Join(dir, "gyro.json") }

func readRecord(dir string) *record {
	b, err := os.ReadFile(recordFile(dir))
	if err != nil {
		return nil
	}
	r := &record{}
	_ = json.Unmarshal(b, r) // a broken file still says that something was switched
	return r
}

func (r *record) save(dir string) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(recordFile(dir), b, 0o644)
}

// playing reports whether the recorded game still runs.
func (r *record) playing() bool {
	return r.PID > 0 && r.Start != "" && startOf(r.PID) == r.Start
}

// startOf is when process pid started (in the kernel's ticks), "" when there is none: a process id
// alone may belong to another program by now.
func startOf(pid int) string {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ""
	}
	s := string(b)
	f := strings.Fields(s[strings.LastIndexByte(s, ')')+1:]) // the name before it may hold anything
	if len(f) < 20 || f[0] == "Z" {
		return ""
	}
	return f[19]
}

// run calls inputplumber, up to three times: it can fail for a moment right after a change.
func run(args ...string) (out string, err error) {
	for try := 0; try < 3; try++ {
		if try > 0 {
			time.Sleep(300 * time.Millisecond)
		}
		if out, err = runOnce(args); err == nil || errors.Is(err, exec.ErrNotFound) || errors.Is(err, context.DeadlineExceeded) {
			break
		}
	}
	return out, err
}

// runOnce calls inputplumber. It must not see what the AppImage and Steam put into the environment
// (LD_LIBRARY_PATH, LD_PRELOAD), so it gets one of its own.
func runOnce(args []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, "inputplumber", args...)
	cmd.Env = []string{"LANG=C.UTF-8"}
	for _, k := range []string{"PATH", "HOME", "USER", "XDG_RUNTIME_DIR", "DBUS_SYSTEM_BUS_ADDRESS"} {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return "", fmt.Errorf("inputplumber did not answer: %w", ctx.Err())
	}
	if err != nil {
		line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
		if line != "" {
			err = fmt.Errorf("%w: %s", err, line)
		}
		return "", fmt.Errorf("inputplumber: %w", err)
	}
	return string(out), nil
}

type row struct{ id, name string }

// table reads the rows of the tables inputplumber prints: │ id │ name │.
func table(s string) []row {
	var out []row
	for _, line := range strings.Split(s, "\n") {
		c := strings.Split(line, "│")
		if len(c) < 4 {
			continue // a border, or the title
		}
		if r := (row{strings.TrimSpace(c[1]), strings.TrimSpace(c[2])}); r.id != "" && r.id != "Id" {
			out = append(out, r)
		}
	}
	return out
}

// device finds the built-in controls: the one called name when there are several, else the first.
func device(name string) (row, error) {
	out, err := run("devices", "list")
	if err != nil {
		return row{}, err
	}
	ds := table(out)
	if len(ds) == 0 {
		return row{}, errors.New("inputplumber manages no controller")
	}
	for _, d := range ds {
		if d.name == name {
			return d, nil
		}
	}
	return ds[0], nil
}

// Available reports whether this device can present its controls as a DualSense.
func Available() bool {
	if _, err := exec.LookPath("inputplumber"); err != nil {
		return false
	}
	out, err := run("targets", "supported-devices")
	if err != nil {
		return false
	}
	for _, t := range table(out) {
		if t.id == dualSense {
			_, err := device("")
			return err == nil
		}
	}
	return false
}

// dualSenses counts the DualSense controllers there are, a real one included.
func dualSenses() int {
	n := 0
	files, _ := filepath.Glob(HidrawGlob)
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && strings.Contains(strings.ToUpper(string(b)), hidID) {
			n++
		}
	}
	return n
}

// restore puts the controls back and forgets the record. It is kept when that fails, to try again.
func restore(dir string, r *record) error {
	d, err := device(r.Name)
	if err != nil {
		return err
	}
	targets := r.Targets
	if len(targets) == 0 {
		targets = []string{usual}
	}
	if _, err := run(append([]string{"device", d.id, "targets", "set"}, targets...)...); err != nil {
		return err
	}
	return os.Remove(recordFile(dir))
}

// present makes the controls a DualSense and waits until it is there.
func present(dir string, stop <-chan os.Signal) error {
	d, err := device("")
	if err != nil {
		return err
	}
	out, err := run("device", d.id, "targets", "list")
	if err != nil {
		return err
	}
	r := &record{Device: d.id, Name: d.name}
	before := dualSenses()
	for _, t := range table(out) {
		if t.id == dualSense {
			before-- // it is one already
		} else {
			r.Targets = append(r.Targets, t.id)
		}
	}
	if err := r.save(dir); err != nil {
		return err
	}
	_, err = run("device", d.id, "targets", "set", dualSense)
	if err == nil {
		err = appear(before, stop)
	}
	if err != nil {
		if rerr := restore(dir, r); rerr != nil {
			err = fmt.Errorf("%w (and the controller could not be put back: %v)", err, rerr)
		}
	}
	return err
}

func appear(before int, stop <-chan os.Signal) error {
	for end := time.Now().Add(Wait); dualSenses() <= before; {
		if time.Now().After(end) {
			return errors.New("the controller did not change within " + Wait.String())
		}
		if err := pause(100*time.Millisecond, stop); err != nil {
			return err
		}
	}
	return pause(Settle, stop)
}

func pause(d time.Duration, stop <-chan os.Signal) error {
	select {
	case <-stop:
		return ErrStopped
	case <-time.After(d):
		return nil
	}
}

// Session is one game being played. Every game the bridge starts has one, with or without gyro, so
// that no other game's controller is changed under its hands.
type Session struct {
	dir  string
	lock *lock
	On   bool   // the controls are a DualSense now
	Note string // why they are not, although that was asked for
}

// Begin is called right before a game starts. want asks for the gyro; other names a game that is
// already running, "" for none. stop ends the waiting. The only error is ErrStopped: without
// gyro the game starts as usual, and Note says why.
func Begin(dir string, want bool, other string, stop <-chan os.Signal) (*Session, error) {
	s := &Session{dir: dir}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		s.fail(want, err.Error())
		return s, nil
	}
	s.lock = openLock(filepath.Join(dir, "games.lock"))
	if !s.lock.alone() {
		s.lock.share()
		s.fail(want, "another game is running")
		return s, nil
	}
	defer s.lock.share()
	if r := readRecord(dir); r != nil {
		if r.playing() {
			s.fail(want, "the last game is still running")
			return s, nil
		}
		if err := restore(dir, r); err != nil {
			s.fail(want, err.Error())
			return s, nil
		}
	}
	if !want {
		return s, nil
	}
	if other != "" {
		s.fail(want, other+" is running")
		return s, nil
	}
	err := present(dir, stop)
	if errors.Is(err, ErrStopped) {
		return s, ErrStopped
	}
	if err != nil {
		s.fail(want, err.Error())
		return s, nil
	}
	s.On = true
	return s, nil
}

func (s *Session) fail(want bool, why string) {
	if want {
		s.Note = "Started without gyro: " + why + "."
	}
}

// Env is env as a game needs it to see the DualSense: Steam asks games to ignore every real
// controller and use its own. Ports packed as AppImages bring an SDL of their own, and one as old
// as 2.0.20 finds no gyro in the DualSense, so SDL is told to use this system's library instead
// (SDL_DYNAMIC_API; it keeps its own when that one cannot be used). Without gyro env is left alone.
func (s *Session) Env(env []string) []string {
	if !s.On {
		return env
	}
	if env == nil {
		env = os.Environ()
	}
	var out []string
	own := false
	for _, e := range env {
		k, _, _ := strings.Cut(e, "=")
		own = own || k == "SDL_DYNAMIC_API"
		switch k {
		case "SDL_GAMECONTROLLER_IGNORE_DEVICES", "SDL_GAMECONTROLLER_ALLOW_STEAM_VIRTUAL_GAMEPAD", "SteamVirtualGamepadInfo":
		default:
			out = append(out, e)
		}
	}
	for _, lib := range SystemSDL {
		if !own && fsutil.Exists(lib) {
			out, own = append(out, "SDL_DYNAMIC_API="+lib), true
		}
	}
	return out
}

// Playing notes the game's process, which may outlive the bridge.
func (s *Session) Playing(pid int) {
	if r := readRecord(s.dir); s.On && r != nil {
		r.PID, r.Start = pid, startOf(pid)
		_ = r.save(s.dir)
	}
}

// End is called when the game has ended, or could not start. When another game was started in the
// meantime, that one puts the controls back at its end.
func (s *Session) End() error {
	defer s.lock.close()
	return putBack(s.dir, s.lock)
}

// Pending reports whether the controls are still to be put back.
func Pending(dir string) bool { return fsutil.Exists(recordFile(dir)) }

// Recover puts the controls back after the bridge was killed during a game, unless a game still
// runs: then Pending stays true.
func Recover(dir string) error {
	if !Pending(dir) {
		return nil
	}
	l := openLock(filepath.Join(dir, "games.lock"))
	defer l.close()
	return putBack(dir, l)
}

// RecoverWhenDone is Recover for a program that stays open: it goes on trying until the controls
// are put back. The first failure is passed to failed.
func RecoverWhenDone(dir string, failed func(error)) {
	for told := false; Pending(dir); time.Sleep(3 * time.Second) {
		if err := Recover(dir); err != nil && !told {
			told = true
			failed(err)
		}
	}
}

func putBack(dir string, l *lock) error {
	if !Pending(dir) || !l.alone() {
		return nil
	}
	r := readRecord(dir)
	if r == nil || r.playing() {
		return nil
	}
	return restore(dir, r)
}
