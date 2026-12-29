package savesync

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fps-bridge/internal/config"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/state"
)

const minakCfg = "ironwail/ironwail.cfg"

// sharedDevice is a device with the default (shared) save space, Ironwail and one mod.
func sharedDevice(t *testing.T, srv *fakeServer, name string) (d Deps, gd, user string) {
	d, _, gd, user = ironwailDevice(t, srv, userDirBuild)
	d.Cfg.DeviceID, d.Cfg.SaveSpace = name, ""
	t.Setenv("XDG_DATA_HOME", filepath.Join(filepath.Dir(filepath.Dir(gd)), "data"))
	return d, gd, user
}

func copies(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		if err == nil && (strings.Contains(p, ".conflict-") || strings.Contains(p, ".before-pull-")) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

// Saves are shared, settings are not: each device's go to its own space and stay there.
func TestSettingsStayOnTheirDevice(t *testing.T) {
	srv := newFake()
	deck, _, deckDir := sharedDevice(t, srv, "deck")
	write(t, filepath.Join(deckDir, "s0.sav"), "save")
	write(t, filepath.Join(deckDir, "ironwail.cfg"), "deck")
	write(t, filepath.Join(PortSettingsDir("ironwail"), "defaults.cfg"), "deck defaults")
	write(t, filepath.Join(PortSettingsDir("ironwail"), "device.cfg"), "deck screen")
	write(t, filepath.Join(PortSettingsDir("ironwail"), "maps", "ad_tower.cfg"), "deck map")
	if res := mustSync(t, deck); res.Local != 1 || res.Settings != 4 || res.Uploaded != 5 {
		t.Fatalf("%+v", res)
	}
	for _, k := range []string{"shared|package/q1|ironwail/s0.sav", "deck|package/q1|" + minakCfg, "deck|engine/ironwail|defaults.cfg",
		"deck|engine/ironwail|device.cfg", "deck|engine/ironwail|maps/ad_tower.cfg"} {
		if srv.files[k] == nil {
			t.Errorf("%s is not on the server", k)
		}
	}
	if len(srv.files) != 5 {
		t.Fatalf("%d files on the server", len(srv.files))
	}

	laptop, _, dir := sharedDevice(t, srv, "laptop")
	write(t, filepath.Join(dir, "ironwail.cfg"), "laptop")
	mustSync(t, laptop)
	if read(t, filepath.Join(dir, "s0.sav")) != "save" || read(t, filepath.Join(dir, "ironwail.cfg")) != "laptop" {
		t.Fatal("the save did not come, or the settings did")
	}
	gone(t, filepath.Join(PortSettingsDir("ironwail"), "defaults.cfg"))
	if string(srv.files["deck|package/q1|"+minakCfg].data) != "deck" || string(srv.files["laptop|package/q1|"+minakCfg].data) != "laptop" {
		t.Fatal("the devices' settings got mixed")
	}
	if p, err := Check(context.Background(), laptop); err != nil || !p.None() {
		t.Fatalf("%+v %v", p, err)
	}
}

// A device that synced its settings with the saves until now moves them without a question,
// whatever the shared space or an old space of its own holds.
func TestSettingsMoveToTheirOwnSpace(t *testing.T) {
	srv := newFake()
	d, _, dir := sharedDevice(t, srv, "deck")
	ini := filepath.Join(d.Cfg.LibraryDir, "uzdoom", "uzdoom.ini")
	write(t, ini, "mine")
	write(t, filepath.Join(dir, "ironwail.cfg"), "mine too")
	srv.files["shared|engine/uzdoom|uzdoom.ini"] = &fakeFile{[]byte("the laptop's"), 4}
	srv.files["deck|engine/uzdoom|uzdoom.ini"] = &fakeFile{[]byte("from long ago"), 2}
	srv.files["deck|engine/uzdoom|gone.ini"] = &fakeFile{[]byte("from long ago"), 1}
	d.State.SavesSpace = "shared"
	d.State.Saves = map[string]state.SaveBase{"engine/uzdoom|uzdoom.ini": {Version: 3, SHA256: "older"}}

	if p, err := Check(context.Background(), d); err != nil || p.Conflicts+p.ToDownload != 0 || p.ToUpload != 2 || d.State.Configs != nil {
		t.Fatalf("%+v %v", p, err)
	}
	d.Game = config.GameQuake2 // whichever game is synced first, all settings move
	mustSync(t, d)
	d.Game = ""
	if f := srv.files["deck|engine/uzdoom|uzdoom.ini"]; string(f.data) != "mine" || f.version != 3 || srv.files["deck|package/q1|"+minakCfg] == nil {
		t.Fatalf("%q %d", f.data, f.version)
	}
	if string(srv.files["shared|engine/uzdoom|uzdoom.ini"].data) != "the laptop's" || read(t, ini) != "mine" {
		t.Fatal("something else changed")
	}
	gone(t, filepath.Join(filepath.Dir(ini), "gone.ini"))
	if res := mustSync(t, d); res.Uploaded+res.Downloaded+res.Conflicts != 0 || len(copies(t, d.Cfg.LibraryDir)) != 0 {
		t.Fatalf("%+v", res)
	}
}

// A device set up anew under its old name: missing settings come back, different ones are asked
// about, and nothing is written into a base game's folder until the player says so.
func TestSettingsComeBackAfterReinstall(t *testing.T) {
	srv := newFake()
	d, root := setup(t, "deck")
	d.API, d.Cfg.SaveSpace = srv, ""
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	id1 := filepath.Join(root, "quake", "id1")
	write(t, filepath.Join(id1, "pak0.pak"), "data")
	d.Cfg.Quake.BaseDir = filepath.Dir(id1)
	d.Cfg.Quake.Ports = []quake.Port{{Name: "vkQuake", Path: fakePort(t, root, "vkquake")}}
	srv.files["deck|engine/uzdoom|uzdoom.ini"] = &fakeFile{[]byte("backup"), 1}
	srv.files["deck|engine/quake-id1|vkquake/vkQuake.cfg"] = &fakeFile{[]byte("backup"), 5}
	ini, cfg := filepath.Join(root, "uzdoom", "uzdoom.ini"), filepath.Join(id1, "vkQuake.cfg")

	if res := mustSync(t, d); res.Downloaded != 1 || read(t, ini) != "backup" {
		t.Fatalf("%+v", res)
	}
	gone(t, cfg)
	if p, err := Check(context.Background(), d); err != nil || !p.None() {
		t.Fatalf("%+v %v", p, err)
	}

	write(t, cfg, "defaults") // the port ran before the player brought the backup here
	res, err := Sync(context.Background(), d)
	if err != nil || res.Conflicts != 1 || read(t, cfg) != "defaults" || len(copies(t, id1)) != 0 {
		t.Fatalf("%+v %v %v", res, err, copies(t, id1))
	}
	p, err := Check(context.Background(), d)
	if err != nil || len(p.Items) != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	if err := Settle(context.Background(), d, p.Items[0].ID, true); err != nil || read(t, cfg) != "backup" {
		t.Fatalf("%v %q", err, read(t, cfg))
	}
	mustSync(t, d)

	os.Remove(cfg)
	if r, err := Pull(context.Background(), d, "deck", true); err != nil || r.Downloaded != 1 || read(t, cfg) != "backup" {
		t.Fatalf("%+v %v", r, err)
	}
}

// Copying another device's settings leaves out its screen, keeps the files here beside the new
// ones, and changes nothing on the server until the next sync.
func TestCopySettings(t *testing.T) {
	srv := newFake()
	deck, gd, dir := sharedDevice(t, srv, "deck")
	cfg := filepath.Join(dir, "ironwail.cfg")
	mine := "bind w +forward\nvid_width \"1920\"\nsensitivity \"3\"\n"
	write(t, cfg, mine)
	write(t, filepath.Join(dir, "s0.sav"), "deck save")
	mustSync(t, deck)
	for path, text := range map[string]string{
		"package/q1|" + minakCfg:       "bind w +back\nvid_width \"2880\"\nvid_height \"1800\"\nsensitivity \"7\"\n",
		"engine/ironwail|defaults.cfg": "sensitivity \"7\"\n",
		"engine/ironwail|device.cfg":   "vid_width \"2880\"\n",
		"package/q1|ironwail/s0.sav":   "laptop's own save",
	} {
		srv.files["laptop|"+path] = &fakeFile{[]byte(text), 1}
	}
	res, err := Pull(context.Background(), deck, "laptop", true)
	if err != nil || res.Downloaded != 2 || len(res.Warnings) > 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if got := read(t, cfg); got != "bind w +back\nvid_width \"1920\"\nsensitivity \"7\"\n" {
		t.Fatalf("%q", got)
	}
	if c := copies(t, dir); len(c) != 1 || read(t, c[0]) != mine {
		t.Fatalf("%v", c)
	}
	gone(t, filepath.Join(PortSettingsDir("ironwail"), "device.cfg"))
	gone(t, filepath.Join(gd, "ironwail.cfg"))
	if read(t, filepath.Join(dir, "s0.sav")) != "deck save" || string(srv.files["deck|package/q1|"+minakCfg].data) != mine {
		t.Fatal("a save, or the server, was changed")
	}
	if res := mustSync(t, deck); res.Uploaded != 2 || res.Conflicts != 0 {
		t.Fatalf("%+v", res)
	}
}

// Every kind of port's own settings file is found.
func TestSettingsOfEveryPort(t *testing.T) {
	srv := newFake()
	d, root := setup(t, "deck")
	d.API = srv
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	t.Setenv("XDG_CONFIG_HOME", "")
	q2, hl := filepath.Join(root, "q2"), filepath.Join(root, "hl")
	d.Cfg.Settings(config.GameQuake2).BaseDir = q2
	d.Cfg.Settings(config.GameHalfLife).BaseDir = hl
	d.Cfg.Settings(config.GameQuake2).Ports = []quake.Port{{Name: "Yamagi Quake II", Path: fakePort(t, root, "yquake2")}}
	d.Cfg.Settings(config.GameHalfLife).Ports = []quake.Port{{Name: "Xash3D FWGS", Path: fakePort(t, root, "xash3d")}}
	d.Cfg.Settings(config.GameBuild).Ports = []quake.Port{{Name: "EDuke32", Path: fakePort(t, root, "eduke32")}, {Name: "Raze", Path: fakePort(t, root, "raze")}}
	d.State.Quake = map[string]state.QuakePackage{"z": {Game: "quake2", BaseDir: q2, Gamedir: "zaero"}, "t": {Game: "halflife", BaseDir: hl, Gamedir: "they"}}
	write(t, filepath.Join(q2, "zaero", "autoexec.cfg"), "the mod's own")
	write(t, filepath.Join(q2, "baseq2", "pak0.pak"), "data")
	for _, f := range []string{".yq2/zaero/config.cfg", ".yq2/zaero/autoexec.cfg", ".yq2/baseq2/config.cfg", ".config/eduke32/eduke32.cfg", ".config/raze/raze.ini"} {
		write(t, filepath.Join(home, f), f)
	}
	write(t, filepath.Join(home, ".config/raze/savegames/x.dsg"), "a save")
	write(t, filepath.Join(hl, "they", "config.cfg"), "hl")
	mustSync(t, d)
	for _, k := range []string{"package/z|yamagi-quake-ii/config.cfg", "package/z|yamagi-quake-ii/autoexec.cfg", "engine/quake2-baseq2|yamagi-quake-ii/config.cfg",
		"engine/eduke32|eduke32.cfg", "engine/raze|raze.ini", "engine/raze|saves/x.dsg", "package/t|xash3d-fwgs/config.cfg"} {
		if srv.files["deck|"+k] == nil {
			t.Errorf("%s is not on the server", k)
		}
	}
	if len(srv.files) != 7 {
		t.Errorf("%d files on the server", len(srv.files))
	}
}
