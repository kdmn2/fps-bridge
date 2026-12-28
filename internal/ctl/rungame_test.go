package ctl

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"fps-bridge/internal/config"
	"fps-bridge/internal/gyro"
	"fps-bridge/internal/playlog"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/state"
)

// fakePlumber answers like InputPlumber 0.83 on a Legion Go S and "plugs in" what is chosen. The
// files beside it say what goes wrong; calls lists what was asked, env what it saw.
const fakePlumber = `#!/bin/sh
d=$(dirname "$0")
echo "$*" >> "$d/calls"; env > "$d/env"
row() { echo "╭────┬────╮"; echo "│ $1 │"; echo "│ Id │ Name │"; shift; while [ $# -gt 0 ]; do echo "├────┼────┤"; echo "│ $1 │ $2 │"; shift 2; done; echo "╰────┴────╯"; }
case "$*" in
"devices list") row "Composite Devices" 3 "Lenovo Legion Go S"; echo "Found 1 composite device(s)";;
"targets supported-devices") row "Supported Target Devices" deck-uhid "Valve Steam Deck Controller" ds5 "Sony DualSense";;
"device 3 targets list") row "Target Devices" $(for t in $(cat "$d/targets"); do echo "$t" x; done);;
"device 3 targets set "*)
  shift 4
  [ -e "$d/refuse" ] && { echo "Error: not allowed" >&2; exit 1; }
  echo "$*" > "$d/targets"
  mkdir -p "$d/hidraw/hidraw9/device"
  id=000028DE:000012FF; [ "$1" = ds5 ] && [ ! -e "$d/slow" ] && id=0000054C:00000CE6
  echo "HID_ID=0003:$id" > "$d/hidraw/hidraw9/device/uevent";;
*) echo "unexpected: $*" >&2; exit 2;;
esac
`

type rig struct {
	t         *testing.T
	home, bin string
	cfg       config.Config
	st        *state.State
}

func newRig(t *testing.T, on bool) *rig {
	home := t.TempDir()
	r := &rig{t: t, home: home, bin: filepath.Join(home, "bin")}
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("PATH", r.bin+":/usr/bin:/bin")
	t.Setenv("LD_LIBRARY_PATH", "/tmp/.mount_x/usr/lib")
	t.Setenv("LD_PRELOAD", "")
	t.Setenv("SDL_GAMECONTROLLER_IGNORE_DEVICES", "0x28de/0x12ff,0x054c/0x0ce6")
	t.Setenv("SDL_GAMECONTROLLER_ALLOW_STEAM_VIRTUAL_GAMEPAD", "1")
	t.Setenv("SteamVirtualGamepadInfo", "/x")
	t.Setenv("SteamAppId", "42")
	r.write("inputplumber", fakePlumber)
	r.write("targets", "deck-uhid\n")
	r.write("hidraw/hidraw9/device/uevent", "HID_ID=0003:000028DE:000012FF\n")
	base := filepath.Join(home, "quake")
	os.MkdirAll(filepath.Join(base, "id1"), 0o755)
	gs := r.cfg.Settings(config.GameQuake)
	gs.BaseDir = base
	gs.Ports = []quake.Port{{Name: "Ironwail", Path: filepath.Join(r.bin, "ironwail"), Gyro: on}}
	r.st = &state.State{}
	r.fast()
	return r
}

func (r *rig) fast() {
	gyro.HidrawGlob = filepath.Join(r.bin, "hidraw/*/device/uevent")
	gyro.Wait, gyro.Settle = 400*time.Millisecond, 10*time.Millisecond
}

func (r *rig) write(name, body string) {
	f := filepath.Join(r.bin, name)
	os.MkdirAll(filepath.Dir(f), 0o755)
	if err := os.WriteFile(f, []byte(body), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(r.bin, name))
	return strings.TrimSpace(string(b))
}

// play is what "fps-bridge play --game quake --port Ironwail" does around the saves syncs.
func (r *rig) play() error {
	want := false
	return Recorded(r.cfg, playlog.Play{Game: "quake", Title: "Quake", Port: "Ironwail"}, func() (*exec.Cmd, error) {
		c, _, err := GamePlayCommand(r.cfg, r.st, "quake", "", "Ironwail", r.home, nil)
		want = WantsGyro(r.cfg, r.st, "quake", "", "Ironwail")
		return c, err
	}, &want)()
}

// game is a port that notes what it finds, then runs body.
func (r *rig) game(body string) {
	r.write("ironwail", "#!/bin/sh\nd=$(dirname \"$0\")\ncat \"$d/targets\" > \"$d/during\"; env > \"$d/game-env\"; echo $$ > \"$d/pid\"\n"+body+"\n")
}

func (r *rig) restored(what string) {
	r.t.Helper()
	if got := r.read("targets"); got != "deck-uhid" || gyro.Pending(config.DataDir()) {
		r.t.Fatalf("%s: controls are %q, still to put back: %v", what, got, gyro.Pending(config.DataDir()))
	}
}

func (r *rig) await(name string) string {
	r.t.Helper()
	for i := 0; i < 500; i++ {
		if s := r.read(name); s != "" {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	r.t.Fatalf("no %s", name)
	return ""
}

func TestGyroNormalExitAndCrash(t *testing.T) {
	r := newRig(t, true)
	was := gyro.SystemSDL
	defer func() { gyro.SystemSDL = was }()
	r.write("libSDL2", "")
	gyro.SystemSDL = []string{"/nowhere/libSDL2", filepath.Join(r.bin, "libSDL2")}
	for body, fails := range map[string]bool{"exit 0": false, "kill -SEGV $$": true} {
		r.game(body)
		if err := r.play(); (err != nil) != fails {
			t.Fatalf("%s: %v", body, err)
		}
		env := r.read("game-env")
		if !strings.Contains(env, "SDL_DYNAMIC_API="+gyro.SystemSDL[1]) {
			t.Fatalf("the port keeps an SDL of its own:\n%s", env)
		}
		if r.read("during") != "ds5" || strings.Contains(env, "SDL_GAMECONTROLLER") || strings.Contains(env, "SteamVirtual") || !strings.Contains(env, "SteamAppId=42") {
			t.Fatalf("%s: targets %q, environment:\n%s", body, r.read("during"), env)
		}
		r.restored(body)
	}
	if env := r.read("env"); strings.Contains(env, "LD_") || strings.Contains(env, "SteamAppId") {
		t.Fatalf("inputplumber got the AppImage's environment:\n%s", env)
	}
	if n := playlog.Open(config.DataDir()).TakeNote(); n != "" {
		t.Fatalf("note: %s", n)
	}
}

func TestGyroSwitchOffTouchesNothing(t *testing.T) {
	r := newRig(t, false)
	r.game("exit 0")
	if err := r.play(); err != nil {
		t.Fatal(err)
	}
	if r.read("calls") != "" || r.read("during") != "deck-uhid" || !strings.Contains(r.read("game-env"), "SDL_GAMECONTROLLER_IGNORE_DEVICES=0x28de/0x12ff") {
		t.Fatalf("calls %q", r.read("calls"))
	}
	r.cfg.Quake.Ports[0].Gyro, r.cfg.Quake.Ports[0].Name = true, "DarkPlaces" // not a port that reads one
	if err := r.play(); err != nil || r.read("calls") != "" {
		t.Fatalf("%v, calls %q", err, r.read("calls"))
	}
}

func TestGyroFailedSwitch(t *testing.T) {
	for _, how := range []string{"refuse", "slow", "gone", "busy"} {
		r := newRig(t, true)
		r.game("exit 0")
		want := map[string]string{"refuse": "not allowed", "slow": "did not change within", "gone": "executable file not found", "busy": "another game is running"}[how]
		switch how {
		case "gone":
			os.Remove(filepath.Join(r.bin, "inputplumber"))
		case "busy": // a game without gyro runs
			s, _ := gyro.Begin(config.DataDir(), false, "", nil)
			defer s.End()
		default:
			r.write(how, "")
		}
		if err := r.play(); err != nil {
			t.Fatalf("%s: the game did not start: %v", how, err)
		}
		if r.read("during") != "deck-uhid" || !strings.Contains(r.read("game-env"), "SDL_GAMECONTROLLER_IGNORE_DEVICES") {
			t.Fatalf("%s: during the game %q", how, r.read("during"))
		}
		os.Remove(filepath.Join(r.bin, "refuse"))
		if err := gyro.Recover(config.DataDir()); err != nil {
			t.Fatal(err)
		}
		if how != "gone" {
			r.restored(how)
		}
		l := playlog.Open(config.DataDir())
		if out := l.Output(l.Plays()[0].ID); !strings.Contains(out, want) {
			t.Fatalf("%s: the game's log says %q", how, out)
		}
		if n := l.TakeNote(); !strings.Contains(n, "Started without gyro") || !strings.Contains(n, want) || l.TakeNote() != "" {
			t.Fatalf("%s: note %q", how, n)
		}
	}
}

func TestGyroGameCannotStart(t *testing.T) {
	r := newRig(t, true)
	r.write("ironwail", "#!/no/such/interpreter\n")
	if err := r.play(); err == nil {
		t.Fatal("started")
	}
	r.restored("failed start")
	if !strings.Contains(r.read("calls"), "set ds5") {
		t.Fatal("never switched")
	}
}

func TestGyroUnknownTargets(t *testing.T) {
	for before, after := range map[string]string{"ds5": "deck-uhid", "": "deck-uhid", "xb360 mouse": "xb360 mouse"} {
		r := newRig(t, true)
		r.write("targets", before+"\n")
		if before == "ds5" {
			r.write("hidraw/hidraw9/device/uevent", "HID_ID=0003:0000054c:00000ce6\n")
		}
		r.game("exit 0")
		if err := r.play(); err != nil || r.read("during") != "ds5" || r.read("targets") != after {
			t.Fatalf("%q: %v, during %q, after %q", before, err, r.read("during"), r.read("targets"))
		}
	}
}

// TestPlayHelper is the bridge's play process for the tests that end it from outside.
func TestPlayHelper(t *testing.T) {
	if os.Getenv("PLAY_HELPER") == "" {
		t.Skip("run by the tests below")
	}
	r := &rig{t: t, home: os.Getenv("HOME"), st: &state.State{}}
	r.bin = filepath.Join(r.home, "bin")
	r.fast()
	if os.Getenv("PLAY_HELPER") == "waiting" {
		gyro.Settle = time.Minute
	}
	gs := r.cfg.Settings(config.GameQuake)
	gs.BaseDir = filepath.Join(r.home, "quake")
	gs.Ports = []quake.Port{{Name: "Ironwail", Path: filepath.Join(r.bin, "ironwail"), Gyro: true}}
	r.play()
}

func (r *rig) helper(mode string) *exec.Cmd {
	cmd := exec.Command(os.Args[0], "-test.run=^TestPlayHelper$")
	cmd.Env = append(os.Environ(), "PLAY_HELPER="+mode)
	if err := cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() {
		cmd.Process.Kill()
		for _, f := range []string{"pid", "inner-pid"} { // nothing may be left for the next test to find
			if pid, _ := strconv.Atoi(r.read(f)); pid > 0 {
				syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})
	return cmd
}

func TestGyroStopped(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT} {
		r := newRig(t, true)
		r.game("trap 'echo yes > \"$d/told\"; exit 0' TERM; while :; do sleep 0.05; done")
		p := r.helper("1")
		r.await("pid")
		time.Sleep(50 * time.Millisecond)
		p.Process.Signal(sig)
		if err := p.Wait(); err != nil {
			t.Fatalf("%v: %v", sig, err)
		}
		if r.read("told") != "yes" {
			t.Fatalf("%v: the game was not asked to end", sig)
		}
		r.restored(sig.String())
	}
	// An AppImage that runs the game as its child and does not pass signals on; the child wants
	// to be told twice.
	r := newRig(t, true)
	r.write("inner", "#!/bin/sh\nd=$(dirname \"$0\")\ntrap 'echo yes > \"$d/told\"' TERM\necho $$ > \"$d/inner-pid\"\nwhile :; do sleep 0.05; done\n")
	r.game("trap : TERM; \"$d/inner\" & while :; do sleep 0.05; done")
	p := r.helper("1")
	inner, _ := strconv.Atoi(r.await("inner-pid"))
	time.Sleep(50 * time.Millisecond)
	p.Process.Signal(syscall.SIGTERM)
	r.await("told")
	p.Process.Signal(syscall.SIGTERM)
	p.Wait()
	r.restored("stopped twice")
	if err := syscall.Kill(inner, 0); err == nil {
		b, _ := os.ReadFile("/proc/" + strconv.Itoa(inner) + "/stat")
		if !strings.Contains(string(b), ") Z ") {
			t.Fatalf("the game still runs: %s", b)
		}
	}
	// Stopped while the controller changes: the game does not start any more.
	r = newRig(t, true)
	r.game("exit 0")
	p = r.helper("waiting")
	for i := 0; r.read("targets") != "ds5" && i < 500; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	p.Process.Signal(syscall.SIGTERM)
	p.Wait()
	r.restored("stopped early")
	if r.read("pid") != "" {
		t.Fatal("the game started")
	}
}

func TestGyroRecovery(t *testing.T) {
	r := newRig(t, true)
	r.game("trap '' HUP; exec sleep 60")
	p := r.helper("1")
	pid, _ := strconv.Atoi(r.await("pid"))
	defer syscall.Kill(pid, syscall.SIGKILL)
	time.Sleep(100 * time.Millisecond)
	p.Process.Kill()
	p.Wait()
	// The game goes on: neither the window nor another game may change the controls now.
	if err := gyro.Recover(config.DataDir()); err != nil || r.read("targets") != "ds5" || !gyro.Pending(config.DataDir()) {
		t.Fatalf("%v, controls %q while the game runs", err, r.read("targets"))
	}
	s, err := gyro.Begin(config.DataDir(), true, "", nil)
	if err != nil || s.On || !strings.Contains(s.Note, "still running") {
		t.Fatalf("a second game: %v %+v", err, s)
	}
	s.End()
	if r.read("targets") != "ds5" {
		t.Fatal("put back while the first game runs")
	}
	syscall.Kill(pid, syscall.SIGKILL)
	time.Sleep(100 * time.Millisecond)
	gyro.RecoverWhenDone(config.DataDir(), func(err error) { t.Error(err) })
	r.restored("next start of the window")
}

// The first game ends while a second one, started without gyro, still runs: the second one's end
// puts the controls back.
func TestGyroTwoGames(t *testing.T) {
	r := newRig(t, true)
	dir := config.DataDir()
	a, err := gyro.Begin(dir, true, "", nil)
	if err != nil || !a.On {
		t.Fatalf("%v %+v", err, a)
	}
	b, _ := gyro.Begin(dir, true, "", nil)
	if b.On || b.Note == "" {
		t.Fatalf("%+v", b)
	}
	a.End()
	if r.read("targets") != "ds5" {
		t.Fatal("changed while a game runs")
	}
	b.End()
	r.restored("second game")
	c, _ := gyro.Begin(dir, true, "Ironwail", nil) // one started outside the bridge
	if c.On || !strings.Contains(c.Note, "Ironwail is running") {
		t.Fatalf("%+v", c)
	}
	c.End()
}

func TestGyroAvailable(t *testing.T) {
	r := newRig(t, true)
	if !gyro.Available() {
		t.Fatal("not found")
	}
	r.write("inputplumber", strings.Replace(fakePlumber, "ds5 \"Sony DualSense\"", "", 1))
	if gyro.Available() {
		t.Fatal("no ds5 target")
	}
	os.Remove(filepath.Join(r.bin, "inputplumber"))
	if gyro.Available() {
		t.Fatal("no inputplumber")
	}
}

func TestGyroIsStored(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.json")
	old := `{"quake":{"basedir":"/q","ports":[{"name":"Ironwail","path":"/x/ironwail"}]}}`
	os.WriteFile(path, []byte(old), 0o600)
	cfg, err := config.Load(path)
	if err != nil || cfg.Quake.Ports[0].Gyro {
		t.Fatalf("%v %+v", err, cfg.Quake)
	}
	c := New(path, cfg)
	if err := c.SetGyro("quake", "Ironwail", true); err != nil {
		t.Fatal(err)
	}
	if again, err := config.Load(path); err != nil || !again.Quake.Ports[0].Gyro {
		t.Fatalf("%v %+v", err, again.Quake)
	}
	c.SetGyro("quake", "Ironwail", false)
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "gyro") {
		t.Fatal("off leaves a trace")
	}
}
