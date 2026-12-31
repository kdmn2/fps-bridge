package ctl

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/config"
	"fps-bridge/internal/runner"
	"fps-bridge/internal/state"
)

func doomSetup(t *testing.T) (config.Config, *state.State, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_DATA_HOME", filepath.Join(dir, "data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	file := func(name, body string) string {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	exe := func(n string) string { return file("bin/"+n, "#!/bin/sh\nexit 0\n") }
	cfg := config.Config{LibraryDir: filepath.Join(dir, "lib"), Ports: []config.Port{
		{Name: "woof-doom", Family: "MBF", Path: exe("woof")},
		{Name: "nugget-doom", Family: "MBF", Path: exe("nugget-doom"), ConfigDir: filepath.Join(dir, "ng")},
		{Name: "uzdoom", Family: "ZDoom", Path: exe("uzdoom"), ConfigDir: filepath.Join(dir, "uz")},
	}}
	iwad := file("DOOM2.WAD", "IWAD")
	// The smallest map with ZScript: one lump and nothing in it.
	zs := "PWAD\x01\x00\x00\x00\x0c\x00\x00\x00" + "\x0c\x00\x00\x00\x00\x00\x00\x00ZSCRIPT\x00"
	pkg := func(title, port, body string) state.Package {
		return state.Package{Title: title, Port: port, ReleaseID: "rel_" + title,
			Preset: runner.NewPreset(title, "x", iwad, []string{file(title+".wad", body)}, nil, false)}
	}
	st := &state.State{Packages: map[string]state.Package{
		"pkg_plain": pkg("Plain", "", "PWAD"), "pkg_nugget": pkg("Boom", "nugget-doom", "PWAD"),
		"pkg_gone": pkg("Eternal", "eternity", "PWAD"), "pkg_zs": pkg("Scripted", "", zs),
	}}
	old := pkg("From an old bridge", "", "PWAD")
	old.Title = ""
	st.Packages["pkg_old"] = old
	return cfg, st, dir
}

func TestDoomPortOfAMap(t *testing.T) {
	cfg, st, _ := doomSetup(t)
	check := func(engine, mod, portID, want, note string) {
		t.Helper()
		cfg.Engine = engine
		m, err := FindDoomMod(st, mod)
		if err != nil {
			t.Fatal(err)
		}
		p, n, err := doomPort(cfg, m, portID)
		if err != nil || p.Name != want || !strings.Contains(n, note) || note == "" && n != "" {
			t.Errorf("%s with %q %q: %+v, %q, %v; want %s", mod, engine, portID, p, n, err, want)
		}
	}
	check("", "Plain", "", "uzdoom", "")
	check("woof-doom", "Plain", "", "woof-doom", "")
	check("woof-doom", "boom", "", "nugget-doom", "") // the server's choice for the map
	check("woof-doom", "Eternal", "", "woof-doom", "made for Eternity, which is not on this device")
	check("woof-doom", "Scripted", "", "uzdoom", "needs what only UZDoom")
	check("woof-doom", "Scripted", "Nugget Doom", "nugget-doom", "") // asked for
	check("woof-doom", "Plain", "nugget-doom", "nugget-doom", "")
	check("not here", "From an old bridge", "", "uzdoom", "")
	if _, _, err := doomPort(cfg, DoomMod{}, "vkdoom"); err == nil {
		t.Error("a port that is not here was chosen")
	}
	cfg.Ports = cfg.Ports[:2]
	check("", "Scripted", "", "nugget-doom", "needs UZDoom")
	cfg.Ports = nil
	if _, _, err := doomPort(cfg, DoomMod{}, ""); err == nil {
		t.Error("no port, and no error")
	}
}

func TestDoomGyro(t *testing.T) {
	cfg, st, _ := doomSetup(t)
	c := New(filepath.Join(t.TempDir(), "config.json"), &cfg)
	for _, p := range cfg.Ports {
		if err := c.SetGyro(config.GameDoom, p.DoomView().Label(), true); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]bool{"nugget-doom": true, "uzdoom": false} {
		if got := WantsGyro(c.Config(), st, config.GameDoom, "pkg_plain", id); got != want {
			t.Errorf("%s: %v", id, got)
		}
	}
}

func TestDoomPlay(t *testing.T) {
	cfg, st, dir := doomSetup(t)
	items := doomItems(cfg, st)
	if len(items) != 5 || !items[0].Ready || items[0].ID == "" {
		t.Fatalf("%+v", items)
	}
	if err := PrepareDoomPlay(cfg, st, "pkg_plain", ""); err != nil {
		t.Fatal(err)
	}
	saves := filepath.Join(dir, "lib", "saves", "pkg_plain", "uzdoom")
	if st, err := os.Stat(saves); err != nil || !st.IsDir() {
		t.Error("no folder for the saves")
	}
	cmd, name, err := DoomPlayCommand(cfg, st, "pkg_plain", "")
	if err != nil || name != "UZDoom" || !strings.HasSuffix(strings.Join(cmd.Args, " "), "DOOM2.WAD -file "+filepath.Join(dir, "Plain.wad")+" -savedir "+saves) {
		t.Errorf("%v %s %v", cmd, name, err)
	}
	cfg.SharedSaves = true
	if cmd, _, _ = DoomPlayCommand(cfg, st, "pkg_plain", ""); strings.Contains(cmd.String(), "-savedir") {
		t.Error("shared saves went to a folder of the map")
	}
	if p := PlayOf(st, config.GameDoom, "plain"); p.PackageID != "pkg_plain" || p.ReleaseID != "rel_Plain" {
		t.Errorf("%+v", p)
	}
	os.Remove(filepath.Join(dir, "Plain.wad"))
	if _, _, err := DoomPlayCommand(cfg, st, "pkg_plain", ""); err == nil || !strings.Contains(err.Error(), "Plain.wad is not there") {
		t.Errorf("%v", err)
	}
	for _, it := range doomItems(cfg, st) {
		if it.ID == "pkg_plain" && (it.Ready || it.Problem == "") {
			t.Errorf("%+v", it)
		}
	}
}

func TestDoomPortOfAnotherGame(t *testing.T) {
	cfg, st, dir := doomSetup(t)
	lumps := func(names ...string) string {
		b := "IWAD" + string(rune(len(names))) + "\x00\x00\x00\x0c\x00\x00\x00"
		for _, n := range names {
			b += "\x0c\x00\x00\x00\x00\x00\x00\x00" + n + strings.Repeat("\x00", 8-len(n))
		}
		return b
	}
	m := DoomMod{Title: "Her", IWAD: filepath.Join(dir, "HERETIC.WAD"), Files: []string{filepath.Join(dir, "Plain.wad")}}
	os.WriteFile(m.IWAD, []byte(lumps("E1M1", "TITLE", "MUS_E1M1")), 0o644)
	cfg.Engine = "nugget-doom"
	p, note, err := doomPort(cfg, m, "")
	if err != nil || p.Name != "uzdoom" || note != "Heretic, which Nugget Doom does not play" {
		t.Errorf("%+v %q %v", p, note, err)
	}
	if _, _, err = doomPort(cfg, m, "nugget-doom"); err == nil || !strings.Contains(err.Error(), "Nugget Doom does not play Heretic") {
		t.Errorf("asked for: %v", err)
	}
	m.Port = "nugget-doom" // the server's choice does not play it either
	if p, _, err = doomPort(cfg, m, ""); err != nil || p.Name != "uzdoom" {
		t.Errorf("%+v %v", p, err)
	}
	cfg.Ports = cfg.Ports[:2]
	if _, _, err = doomPort(cfg, m, ""); err == nil || !strings.Contains(err.Error(), "none of the source ports here plays Heretic") {
		t.Errorf("no port: %v", err)
	}
	dsda := filepath.Join(dir, "bin", "dsda-doom")
	os.WriteFile(dsda, []byte("#!/bin/sh\n"), 0o755)
	cfg.Ports = append(cfg.Ports, config.Port{Name: "dsda-doom", Family: "PrBoom", Path: dsda, Compat: "9"})
	pk := st.Packages["pkg_plain"]
	pk.Preset = runner.NewPreset("Plain", "x", m.IWAD, m.Files, nil, false)
	st.Packages["pkg_plain"] = pk
	cmd, name, err := DoomPlayCommand(cfg, st, "pkg_plain", "")
	if err != nil || name != "DSDA-Doom" || !strings.Contains(cmd.String(), "HERETIC.WAD -heretic -file") || strings.Contains(cmd.String(), "-complevel") {
		t.Errorf("%v %s %v", cmd, name, err)
	}
}

func TestDoomGameOnItsOwn(t *testing.T) {
	cfg, st, dir := doomSetup(t)
	wad := func(name string, lumps ...string) string {
		b := "PWAD" + string(rune(len(lumps))) + "\x00\x00\x00\x0c\x00\x00\x00"
		for _, n := range lumps {
			b += "\x0c\x00\x00\x00\x00\x00\x00\x00" + n + strings.Repeat("\x00", 8-len(n))
		}
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(b), 0o644)
		return p
	}
	dd, hexen := wad("a/HEXDD.WAD", "TITLE", "MAP60", "CLUS1MSG"), wad("b/HEXEN.WAD", "TITLE", "MAP01", "WINNOWR")
	st.DoomGames = map[string]state.DoomGame{"hexdd": {Title: "Deathkings", IWAD: dd, BaseIWAD: hexen}}
	cfg.Engine = "nugget-doom"
	cmd, name, err := DoomPlayCommand(cfg, st, "game_hexdd", "")
	if err != nil || name != "UZDoom" || !strings.Contains(cmd.String(), "-iwad "+dd) || strings.Contains(cmd.String(), "-file") ||
		!slices.Contains(cmd.Env, "DOOMWADDIR="+filepath.Dir(hexen)) || !strings.Contains(cmd.String(), "game_hexdd") {
		t.Errorf("%v %v %s %v", cmd, cmd.Env, name, err)
	}
	if p := PlayOf(st, config.GameDoom, "game_hexdd"); p.PackageID != "game_hexdd" || p.Title != "Deathkings" {
		t.Errorf("record: %+v", p)
	}
	dsda := filepath.Join(dir, "bin", "dsda-doom")
	os.WriteFile(dsda, []byte("#!/bin/sh\n"), 0o755)
	cfg.Ports = []config.Port{{Name: "dsda-doom", Family: "PrBoom", Path: dsda}}
	if cmd, _, err = DoomPlayCommand(cfg, st, "game_hexdd", ""); err != nil || !strings.Contains(cmd.String(), "-iwad "+hexen+" -hexen -file "+dd) {
		t.Errorf("DSDA: %v %v", cmd, err)
	}
	os.Remove(hexen)
	if _, _, err = DoomPlayCommand(cfg, st, "game_hexdd", ""); err == nil || !strings.Contains(err.Error(), "HEXEN.WAD is not there") {
		t.Errorf("original gone: %v", err)
	}
}

func TestGamesInTheLibrary(t *testing.T) {
	lib := withGames([]LibraryCollection{{Collection: bmm.Collection{CollectionID: "c1"}}}, []bmm.BaseGame{
		{Slug: "hexen", Title: "Hexen", Family: "doom", Files: []bmm.BaseGameFile{{}}}, {Slug: "doom2", Title: "Doom II", Family: "doom", Files: []bmm.BaseGameFile{{}}},
		{Slug: "id1", Title: "Quake", Family: "quake", Files: []bmm.BaseGameFile{{}}}},
		func(game, id string) bool { return id == "game_hexen" })
	if len(lib) != 2 || len(lib[1].Items) != 2 || lib[1].Items[0].ID != "game_doom2" || !lib[1].Items[1].Downloaded || lib[1].Noun() != "game" {
		t.Fatalf("%+v", lib)
	}
	none := func(string) []string { return nil }
	for _, sel := range []string{"games", "game_hexen"} {
		pl := planGames([]string{sel}, lib, none, []string{"doom", "quake"}, "")
		if len(pl) != 1 || pl[0].game != "doom" || len(pl[0].selected) != 1 || pl[0].selected[0] != sel {
			t.Errorf("%s: %+v", sel, pl)
		}
	}
}
