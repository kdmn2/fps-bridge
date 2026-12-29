package portset

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fps-bridge/internal/config"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/savesync"
	"fps-bridge/internal/state"
)

const ironwailPlayed = "unbindall\nbind \"\\\" \"+mlook\"\nbind \"w\" \"+forward\"\nbind \"MOUSE1\" \"+attack\"\nbind \"RTRIGGER\" \"+attack\"\n" +
	"bind \"F6\" \"echo Quicksaving...; wait; save quick\"\n_cl_name \"kid\"\nfov \"90\"\ngamma \"0.95\"\ngyro_calibration_x \"0.4\"\n" +
	"host_maxfps \"250\"\nm_pitch \"0.022\"\nsaved1 \"7\"\nscr_sbarscale \"1.666667\"\nsensitivity \"4\"\nvid_width \"1280\"\nvid_restart\n+mlook\n"

func ironwailDevice(t *testing.T) *device {
	d := newDevice(t)
	d.base = filepath.Join(d.home, "quake")
	d.yq2 = filepath.Join(d.home, ".ironwail")
	d.port = quake.Port{Name: "Ironwail", Path: "/usr/bin/ironwail"}
	d.cfg.Settings(config.GameQuake).BaseDir = d.base
	d.st = &state.State{Quake: map[string]state.QuakePackage{"a": {Game: "quake", Title: "Arcane Dimensions", BaseDir: d.base, Gamedir: "ad"}}}
	for _, m := range []string{"ad", "other"} {
		os.MkdirAll(filepath.Join(d.base, m), 0o755)
	}
	return d
}

func (d *device) ironwailConfig(gamedir, body string, age time.Duration) {
	d.t.Helper()
	p := filepath.Join(d.home, ".ironwail", gamedir, "ironwail.cfg")
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		d.t.Fatal(err)
	}
	at := time.Now().Add(-age)
	os.Chtimes(p, at, at)
}

func TestIronwail(t *testing.T) {
	d := ironwailDevice(t)
	edit := func() *Editor { return Edit(d.cfg, d.st, config.GameQuake, d.port, d.home) }
	d.ironwailConfig("ad", ironwailPlayed, time.Minute)
	e := edit()
	if e.Value(d.setting("sensitivity")) != "4" || strings.Join(e.Keys("echo Quicksaving...; wait; save quick", false), "") != "F6" {
		t.Fatal("the last config is not shown")
	}
	d.must(e.Set(d.setting("m_pitch"), "-0.022"))
	d.must(e.Set(d.setting("gamma"), "0.80"))
	d.must(e.Set(d.setting("vid_vsync"), "1"))
	d.must(e.SetOwn("set r_wateralpha 0.6"))
	if was, err := e.Bind("impulse 7", e.Scheme.PadKey("TRIG_RIGHT")); err != nil || was != "+attack" {
		t.Fatalf("bind: %q %v", was, err)
	}
	args, file := d.run("other")
	if args != "+exec fps-bridge.cfg" { // Ironwail reads 255 characters of arguments
		t.Fatalf("args %q", args)
	}
	for _, want := range []string{`sensitivity "4"`, `m_pitch "-0.022"`, `gamma "0.80"`, `vid_vsync "1"`, `r_wateralpha "0.6"`, `bind RTRIGGER "impulse 7"`, `bind "w" "+forward"`} {
		if !strings.Contains("\n"+file, "\n"+want+"\n") {
			t.Fatalf("%s is missing:\n%s", want, file)
		}
	}
	for _, no := range []string{"set ", "saved1", "gyro_calibration", "vid_width", "sbarscale", "_cl_name", "vid_restart"} {
		if strings.Contains(file, no) {
			t.Fatalf("%s is in the file:\n%s", no, file)
		}
	}
	if got := strings.Join(Args(d.port, ""), " "); got != "+gamma 0.80 +vid_vsync 1" {
		t.Fatalf("base game: %q", got)
	}
	synced, _ := os.ReadFile(filepath.Join(Dir("ironwail"), FileName))
	if text, _, _ := strings.Cut(string(synced), ownMark); strings.Contains(text, "\nset ") || strings.Contains(text, "gamma") {
		t.Fatalf("synced:\n%s", synced)
	}

	// Changed in the game's menu.
	w := NewWatch(d.cfg, config.GameQuake, d.port, "other", "Other", d.home)
	next := strings.Replace(ironwailPlayed, `fov "90"`, `fov "110"`, 1) + "vid_vsync \"1\"\nr_wateralpha \"0.6\"\n"
	next = strings.NewReplacer(`gamma "0.95"`, `gamma "0.8"`, `m_pitch "0.022"`, `m_pitch "-0.022"`, `"RTRIGGER" "+attack"`, `"RTRIGGER" "impulse 7"`).Replace(next)
	d.ironwailConfig("other", next, 0)
	d.must(w.Ended())
	c := LastChanged()
	if c == nil || len(c.Changes) != 1 || c.Changes[0] != (Change{Var: "fov", From: "90", To: "110"}) {
		t.Fatalf("changes: %+v", c)
	}
	d.must(edit().OnlyHere(c))
	if _, file := d.run("other"); !strings.Contains(file, "\nfov \"110\"\n") {
		t.Fatalf("only here:\n%s", file)
	}
}

func TestSchemes(t *testing.T) {
	for _, name := range []string{"Yamagi Quake II", "Ironwail"} {
		s := SchemeFor(quake.Port{Name: name})
		vars, cmds := map[string]bool{}, map[string]bool{}
		for _, tab := range s.Tabs {
			for _, x := range tab.Settings {
				if vars[x.Var] || notSettings.MatchString(x.Var) {
					t.Errorf("%s: %s is there twice or never passed on", name, x.Var)
				}
				if !x.Device && savesync.PerDevice.MatchString(x.Var) {
					t.Errorf("%s: %s would be left out when read", name, x.Var)
				}
				vars[x.Var] = true
			}
		}
		for _, a := range append(append([]Action{}, s.Move...), s.Fight...) {
			if cmds[a.Cmd] {
				t.Errorf("%s: %s is there twice", name, a.Cmd)
			}
			cmds[a.Cmd] = true
		}
		for _, k := range []string{"BTN_SOUTH", "SHOULDR_LEFT", "TRIG_RIGHT", "STICK_LEFT", "DP_UP"} {
			if p := s.PadKey(k); !IsPadKey(p) || KeyLabel(p) != KeyLabel(k) {
				t.Errorf("%s: %s is %q (%s)", name, k, p, KeyLabel(p))
			}
		}
	}
}
