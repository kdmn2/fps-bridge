//go:build linux

package gui

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"fps-bridge/internal/config"
	"fps-bridge/internal/ctl"
	"fps-bridge/internal/gamepad"
	"fps-bridge/internal/playlog"
	"fps-bridge/internal/portget"
	"fps-bridge/internal/portset"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/state"
	"fps-bridge/internal/syncer"
)

// fuzzDevice is a device with ports for every game, installed maps, plays, and a server with
// more maps in several collections.
func fuzzDevice(t *testing.T) (*ctl.Controller, []string) {
	home := t.TempDir()
	bin := filepath.Join(home, "bin")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("PATH", bin)
	t.Setenv("APPIMAGE", "")
	mk := func(path, body string) string {
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	var programs []string
	builds := 0
	port := func(name, file string) quake.Port {
		p := mk(filepath.Join(bin, file), "#!/bin/sh\nexit 0\n")
		programs = append(programs, p)
		return quake.Port{Name: name, Path: p}
	}
	families := []string{"quake", "quake2", "halflife", "build", "doom"}
	base := map[string]string{"quake": "quake", "quake2": "quake2", "halflife": "halflife", "build": "duke3d", "doom": "doom2"}
	var pkgs, cols []any
	st, _ := state.Load(config.DataDir())
	for f, fam := range families {
		var ids []string
		for i := range 25 {
			id := fmt.Sprintf("pkg_%s_%d", fam, i)
			ids = append(ids, id)
			title := fmt.Sprintf("%s map %d %s", fam, i, strings.Repeat("with a long name ", i%4))
			pkgs = append(pkgs, map[string]any{"packageId": id, "family": fam, "title": title, "latestReleaseId": "rel_" + id, "baseGame": base[fam]})
			if i < 12 && fam == "doom" {
				wad := mk(filepath.Join(home, "library", "releases", id, "map.wad"), "x")
				st.Packages[id] = state.Package{Title: title, ReleaseID: "rel_" + id, Port: []string{"", "nugget-doom", "gone"}[i%3],
					IWAD: mk(filepath.Join(home, "doom", "DOOM2.WAD"), "x"), Files: []string{wad}}
			}
			if i < 12 && f < 3 {
				dir := filepath.Join(home, fam)
				mk(filepath.Join(dir, "mod"+strconv.Itoa(i), "maps", "start.bsp"), "x")
				st.Quake[id] = state.QuakePackage{Game: fam, Title: title, ReleaseID: "rel_" + id, BaseDir: dir, Gamedir: "mod" + strconv.Itoa(i), StartMap: "start", Files: []string{"maps/start.bsp"}}
			}
		}
		cols = append(cols, map[string]any{"collectionId": "col_" + fam, "family": fam, "name": "All of " + fam, "packageIds": ids},
			map[string]any{"collectionId": "few_" + fam, "family": fam, "name": "A few", "packageIds": ids[:3]})
	}
	cols = append(cols, map[string]any{"collectionId": "empty", "name": "Empty", "packageIds": []string{}})
	os.MkdirAll(config.DataDir(), 0o755)
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	// Ports to download: a new one, one for a port that is here already, and one whose file is gone.
	program := []byte("#!/bin/sh\nexit 0\n#")
	sum := fmt.Sprintf("%x", sha256.Sum256(program))
	var mu sync.Mutex
	onServer := map[string][]byte{}
	for i := range 6 {
		onServer[fmt.Sprintf("package/pkg_quake_%d/ironwail/s0.sav", i)] = []byte("server")
		mk(filepath.Join(home, "quake", "mod"+strconv.Itoa(i), "s0.sav"), "here")
	}
	saves := func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/saves/v1/devices/"), "/files")
		name = strings.TrimPrefix(name, "/")
		if name == "" {
			items := []any{}
			for n, d := range onServer {
				p := strings.SplitN(n, "/", 3)
				items = append(items, map[string]any{"scope": p[0] + "/" + p[1], "path": p[2], "size": len(d), "sha256": fmt.Sprintf("%x", sha256.Sum256(d)), "modifiedAt": "2026-12-27T19:25:53Z", "version": 1})
			}
			json.NewEncoder(w).Encode(map[string]any{"items": items})
			return
		}
		name = strings.Replace(name, "%2F", "/", 1)
		if r.Method == http.MethodPut {
			onServer[name], _ = io.ReadAll(r.Body)
			json.NewEncoder(w).Encode(map[string]any{"version": 1})
			return
		}
		w.Write(onServer[name])
	}
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/index.json" {
			builds++
			var apps []any
			for _, n := range []string{"ironwail", "quakespasm", "yquake2", "NBlood", "Nugget-Doom", "Helion"} {
				s := sum
				if builds%3 == 0 { // built again
					s = strings.Repeat("0", 64)
				}
				v := "r" + strconv.Itoa(builds/3)
				apps = append(apps, map[string]any{"id": n, "version": v, "published": "2026-12-27T19:25:53Z", "files": []any{map[string]any{
					"name": n + "-" + v + "-x86_64.AppImage", "kind": "appimage", "size": len(program), "sha256": s, "url": srv.URL + "/files/" + n}}})
			}
			json.NewEncoder(w).Encode(map[string]any{"schema": 1, "apps": apps})
			return
		}
		if n, ok := strings.CutPrefix(r.URL.Path, "/files/"); ok && n != "Helion" {
			w.Write(program)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// Quake's maps want another pak0.pak than the device's, and the server has it: syncs ask.
		if id, ok := strings.CutPrefix(r.URL.Path, "/api/v1/packages/pkg_quake_"); ok {
			json.NewEncoder(w).Encode(map[string]any{"packageId": "pkg_quake_" + id, "family": "quake", "title": "Map " + id, "latestReleaseId": "rel_" + id})
			return
		}
		if _, ok := strings.CutSuffix(r.URL.Path, "/manifest"); ok {
			json.NewEncoder(w).Encode(map[string]any{"rootReleaseId": "rel", "family": "quake", "layout": map[string]any{"model": "gamedir", "gamedir": "m"},
				"iwad":      map[string]any{"gameId": "quake", "title": "Quake", "baseDir": "id1", "identFile": "pak0.pak", "trustedSha256": []string{sum}},
				"loadOrder": []any{map[string]any{"fileId": "gone", "name": "m.zip", "size": 1, "sha256": sum}}})
			return
		}
		// Every save here differs from the server's until it is settled.
		if strings.HasPrefix(r.URL.Path, "/saves/v1/devices/") {
			saves(w, r)
			return
		}
		switch r.URL.Path {
		case "/api/v1/files/pak":
			w.Write(program)
		case "/api/v1/basegames":
			json.NewEncoder(w).Encode(map[string]any{"items": []any{map[string]any{"slug": "quake", "title": "Quake", "family": "quake", "baseDir": "id1", "identFile": "pak0.pak",
				"files": []any{map[string]any{"fileId": "pak", "path": "id1/pak0.pak", "size": len(program), "sha256": sum}}}}})
		case "/api/v1/collections":
			json.NewEncoder(w).Encode(map[string]any{"items": cols})
		case "/api/v1/packages":
			json.NewEncoder(w).Encode(map[string]any{"items": pkgs})
		default:
			http.NotFound(w, r)
		}
	}))
	wasIndex, wasFiles := portget.IndexURL, portget.FilesAt
	portget.IndexURL, portget.FilesAt = srv.URL+"/index.json", srv.URL+"/files/"
	t.Cleanup(func() { srv.Close(); portget.IndexURL, portget.FilesAt = wasIndex, wasFiles })
	cfg := &config.Config{ServerURL: srv.URL, Token: "tok", SavesToken: "tok", LibraryDir: filepath.Join(home, "library")}
	mk(filepath.Join(home, "quake", "id1", "pak0.pak"), "x")
	mk(filepath.Join(home, "quake2", "baseq2", "pak0.pak"), "x")
	mk(filepath.Join(home, "halflife", "valve", "halflife.wad"), "x")
	set := func(g string, ps ...quake.Port) {
		cfg.Settings(g).Ports = ps
		if g != "build" {
			cfg.Settings(g).BaseDir = filepath.Join(home, g)
		}
	}
	set("quake", port("Ironwail", "ironwail"), port("vkQuake", "vkquake"), port("DarkPlaces", "darkplaces"))
	set("quake2", port("Yamagi Quake II", "yquake2"))
	set("halflife", port("Xash3D FWGS", "xash3d"))
	set("build", port("EDuke32", "eduke32"))
	cfg.IWADDir = filepath.Join(home, "doom")
	cfg.Ports = []config.Port{{Name: "uzdoom", Family: "ZDoom", ConfigDir: filepath.Join(home, "uz"), Path: port("", "uzdoom").Path},
		{Name: "nugget-doom", Family: "MBF", ConfigDir: filepath.Join(home, "ng"), Path: port("", "nugget-doom").Path},
		{Name: "helion", Family: "PrBoom", ConfigDir: filepath.Join(home, "he"), Path: port("", "helion").Path},
		{Name: "woof", Path: port("", "woof").Path}}
	mk(filepath.Join(home, "uz", "uzdoom.ini"), "[GlobalSettings]\nfreelook=true\n\n[Doom.Player]\nfov=90\n\n[Doom.Bindings]\nmouse1=+attack\nPad_A=+use\n")
	mk(filepath.Join(home, "ng", "nugget-doom.cfg"), "freelook 0\ninput_fire ctrl, mouse1, rt\n")
	mk(filepath.Join(home, "he", "config.ini"), "\ufeff[engine]\nmouse.look = True\n\n[keys]\nControlLeft = [\"Attack\"]\nControlRight = [\"Attack\"]\nMouseWheelUp = [\"NextWeapon\", \"AutoMapIncrease\"]\n")
	cfg.ApplyDefaults()
	if err := cfg.Save(config.DefaultPath()); err != nil {
		t.Fatal(err)
	}
	return ctl.New(config.DefaultPath(), cfg), programs
}

// The window must survive anything pressed in any order, several things in one frame included: a
// press can change the page, the port or the lists that the rest of the same frame still draws.
//
//	FUZZ_FRAMES=200000 FUZZ_SEED=3 go test -race -run RandomPresses ./internal/gui
func TestRandomPresses(t *testing.T) {
	frames, seed := 3000, int64(1)
	if n, _ := strconv.Atoi(os.Getenv("FUZZ_FRAMES")); n > 0 {
		frames = n
	}
	if n, _ := strconv.Atoi(os.Getenv("FUZZ_SEED")); n > 0 {
		seed = int64(n)
	}
	was := replaceProcess
	defer func() { replaceProcess = was }()
	started := 0
	replaceProcess = func(string, []string, []string) error { started++; return os.ErrPermission }

	c, programs := fuzzDevice(t)
	good := c.Config().Clone()
	topDir = os.Getenv("HOME") // never this machine's own folders
	defer func() { topDir = "/" }()
	u := newUI(c)
	u.reload()
	rnd := rand.New(rand.NewSource(seed))
	var router input.Router
	var ops op.Ops
	size := image.Pt(1280, 800)
	now := time.Now()
	var trace []string
	note := func(f string, a ...any) {
		if trace = append(trace, fmt.Sprintf(f, a...)); len(trace) > 25 {
			trace = trace[1:]
		}
	}
	frame := 0
	defer func() {
		if e := recover(); e != nil {
			t.Fatalf("seed %d, frame %d: %v\nbefore it: %s\n%s", seed, frame, e, strings.Join(trace, "; "), debug.Stack())
		}
	}()
	keys := []key.Name{key.NameUpArrow, key.NameDownArrow, key.NameLeftArrow, key.NameRightArrow, key.NameEscape, key.NamePageUp,
		key.NamePageDown, key.NameReturn, key.NameSpace, key.NameTab, "A", "`", key.NameF11}
	seen := map[string]int{}
	var lastAsk *syncer.BaseQuestion
	// Begin where there are saves to choose: later the presses may have removed the mods they are of.
	u.checkSaves()
	for i := 0; len(u.conflicts()) == 0 && i < 500; i++ {
		select {
		case fn := <-pending:
			fn()
		case <-time.After(10 * time.Millisecond):
		}
	}
	u.open(screenServer)
	at := func() f32.Point { return f32.Pt(rnd.Float32()*float32(size.X), rnd.Float32()*float32(size.Y)) }
	for ; frame < frames; frame++ {
		var evs []event.Event
		for range 1 + rnd.Intn(4) {
			switch k := rnd.Intn(100); {
			case k < 30: // a tap somewhere, sometimes on the bar along the top
				p := at()
				if rnd.Intn(5) == 0 {
					p.Y = 30 * u.scale
				}
				id := pointer.ID(rnd.Intn(3))
				note("tap %.0f,%.0f", p.X, p.Y)
				evs = append(evs, pointer.Event{Kind: pointer.Press, Source: pointer.Touch, PointerID: id, Position: p, Buttons: pointer.ButtonPrimary, Time: time.Duration(frame) * time.Millisecond},
					pointer.Event{Kind: pointer.Release, Source: pointer.Touch, PointerID: id, Position: p, Time: time.Duration(frame) * time.Millisecond})
			case k < 60: // a control that is, or was, on screen
				if len(u.nav.entries) == 0 {
					continue
				}
				e := u.nav.entries[rnd.Intn(len(u.nav.entries))]
				if e.clk != nil && e.clk != &u.exitBtn {
					note("press %d.%d", e.zone, e.index)
					for range 1 + rnd.Intn(2) {
						e.clk.Click()
					}
				}
			case k < 80:
				a := gamepad.Action(rnd.Intn(int(gamepad.NextTab) + 2))
				note("pad %d", a)
				for range 1 + rnd.Intn(3) {
					select {
					case u.pads <- a:
					default:
					}
				}
			case k < 90:
				n := keys[rnd.Intn(len(keys))]
				note("key %s", n)
				evs = append(evs, key.Event{Name: n, State: key.Press}, key.Event{Name: n, State: key.Release})
			case k < 93:
				p := at()
				note("scroll")
				evs = append(evs, pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: p, Scroll: f32.Pt(0, float32(rnd.Intn(2000)-1000))})
			case k < 95:
				size = []image.Point{{1280, 800}, {1920, 1200}, {640, 400}, {300, 200}, {3840, 2160}, {1, 1}}[rnd.Intn(6)]
				note("size %v", size)
			case k < 97: // a port is being replaced by its updater, or is back
				p := programs[rnd.Intn(len(programs))]
				if os.Remove(p) != nil {
					os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755)
				}
				note("port %s", filepath.Base(p))
			case k < 98 && rnd.Intn(2) == 0:
				note("look for ports")
				u.offersAt = time.Time{}
				u.lookForPorts()
			case k < 98 && rnd.Intn(2) == 0: // the player's own version is back, and a sync will ask
				if !u.c.Job().Running {
					os.WriteFile(filepath.Join(os.Getenv("HOME"), "quake", "id1", "pak0.pak"), []byte("x"), 0o644)
					u.c.Update(func(n *config.Config) { // typing may have spoiled these
						n.ServerURL, n.Token, n.HiddenGames = good.ServerURL, good.Token, good.HiddenGames
						n.Settings("quake").BaseDir = good.For("quake").BaseDir
					})
					u.setFilter("quake")
					u.checked["pkg_quake_3"] = true
					u.startSync()
				}
				note("sync")
			case k < 98:
				u.gyroHere = !u.gyroHere
				note("gyro %v", u.gyroHere)
			case k < 99:
				note("after a game")
				u.changed = &portset.Changed{Port: "yamagi-quake-ii", Game: "quake2", Gamedir: "mod1", Title: "Mod", Changes: []portset.Change{{Var: "fov", From: "90", To: "100"}, {Key: "f", From: "+attack", To: ""}}}
				u.crash.play = &playlog.Play{ID: "x", Title: "Mod", Game: "quake2", Port: "Yamagi", Detail: "it broke", Started: now}
			default:
				note("reload")
				u.reload()
				if !u.c.Job().Running { // another device saved something
					u.c.Update(func(n *config.Config) { // typing may have spoiled these
						n.ServerURL, n.SavesToken, n.DeviceID, n.SaveSpace = good.ServerURL, good.SavesToken, good.DeviceID, good.SaveSpace
						n.Settings("quake").BaseDir = good.For("quake").BaseDir
					})
					i := strconv.Itoa(rnd.Intn(6))
					os.WriteFile(filepath.Join(os.Getenv("HOME"), "quake", "mod"+i, "s0.sav"), []byte(fmt.Sprint("here ", frame)), 0o644)
					req, _ := http.NewRequest(http.MethodPut, good.ServerURL+"/saves/v1/devices/other/files/package/pkg_quake_"+i+"/ironwail/s0.sav", strings.NewReader(fmt.Sprint("there ", frame)))
					if resp, err := http.DefaultClient.Do(req); err == nil {
						resp.Body.Close()
					}
					u.checkSaves()
				}
			}
		}
		if len(u.conflicts()) > 0 && rnd.Intn(8) == 0 {
			note("to the saves")
			u.open(screenServer)
		}
		router.Queue(evs...)
		ops.Reset()
		now = now.Add(time.Duration(rnd.Intn(400)) * time.Millisecond)
		u.draw(layout.Context{Ops: &ops, Now: now, Source: router.Source(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}, size, 1)
		router.Frame(&ops)
		seen[fmt.Sprintf("screen %d", u.screen)]++
		if u.screen == screenGames {
			seen[fmt.Sprintf("%s/%s tab %d", u.section, u.portLabel, u.tab)]++
		}
		if n := len(u.conflicts()); u.screen == screenServer && n > 0 {
			seen["frames with saves to choose"]++
		}
		if q := u.asked.q; q != nil {
			seen["frames with a question"]++
			if q != lastAsk {
				seen["questions"]++
			}
			lastAsk = q
		}
		if u.binding != nil {
			seen["choosing a key"]++
		}
		if u.choosing != nil {
			seen["choosing a port"]++
		}
		if b := u.browsing; b != nil {
			if seen["choosing a path"]++; b.dir != "" && !inTop(b.dir) {
				t.Fatalf("got to %s", b.dir)
			}
		}
	}
	for i := 0; (len(u.getting) > 0 || u.offersBusy) && i < 500; i++ { // downloads end before their folder goes
		select {
		case fn := <-pending:
			fn()
		case <-time.After(10 * time.Millisecond):
		}
	}
	for _, o := range u.offers {
		if o.Now {
			seen["ports downloaded"]++
		}
	}
	u.c.Cancel()
	for i := 0; u.c.Job().Running && i < 200; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	seen["games started"] = started
	if olds, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), "quake", "id1", "*.old*")); len(olds) > 0 {
		seen["files replaced"] = len(olds)
	}
	if olds, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), "quake", "*", "s0.before-pull-*")); len(olds) > 0 {
		seen["server saves taken"] = len(olds)
	}
	if frames >= 3000 && seen["frames with saves to choose"] == 0 {
		t.Error("no saves were ever to choose")
	}
	if frames >= 100000 && seen["server saves taken"] == 0 {
		t.Error("the server's version of a save was never chosen")
	}
	if frames >= 3000 && seen["choosing a path"] == 0 {
		t.Error("never looked for a folder")
	}
	if frames >= 3000 && seen["choosing a port"] == 0 {
		t.Error("never chose the port of a map")
	}
	if frames >= 3000 && seen["questions"] == 0 {
		t.Error("no sync ever asked anything")
	}
	if frames > 3000 || testing.Verbose() {
		for k, n := range seen {
			t.Log(k, n)
		}
	}
	for s := range topSections {
		if seen[fmt.Sprintf("screen %d", topSections[s].screen)] == 0 {
			t.Errorf("never got to %s", topSections[s].name)
		}
	}
}
