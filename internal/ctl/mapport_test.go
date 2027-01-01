package ctl

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fps-bridge/internal/config"
	"fps-bridge/internal/playlog"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/state"
)

// portDevice has two Quake ports, one mod and two Doom ports with two maps, one of Heretic.
func portDevice(t *testing.T) (*Controller, *state.State) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("PATH", "")
	file := func(p, text string) string {
		p = filepath.Join(home, p)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o755)
		return p
	}
	base := filepath.Join(home, "quake")
	file("quake/id1/pak0.pak", "x")
	file("quake/ad/x", "x")
	cfg := &config.Config{LibraryDir: filepath.Join(home, "bridge"), Ports: []config.Port{
		{Name: "uzdoom", Family: "ZDoom", Path: file("bin/uzdoom", "x")}, {Name: "nugget-doom", Family: "MBF", Path: file("bin/nugget-doom", "x")}}}
	q := cfg.Settings(config.GameQuake)
	q.BaseDir = base
	q.Ports = []quake.Port{{Name: "Ironwail", Path: file("bin/ironwail", "x")}, {Name: "vkQuake", Path: file("bin/vkquake", "x")}}
	st, err := state.Load(config.DataDir())
	if err != nil {
		t.Fatal(err)
	}
	st.Quake = map[string]state.QuakePackage{"p_ad": {Title: "Arcane", Game: "quake", BaseDir: base, Gamedir: "ad", StartMap: "start", Files: []string{"x"}}}
	wad := file("maps/a.wad", "PWAD")
	st.Packages = map[string]state.Package{
		"p_doom": {Title: "A Doom map", IWAD: file("iwad/DOOM2.WAD", "IWAD"), Files: []string{wad}},
		"p_her":  {Title: "A Heretic map", IWAD: file("iwad/HERETIC.WAD", lumps("E1M1", "TITLE", "MUS_E1M1")), Files: []string{wad}},
	}
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	return New(filepath.Join(home, "config.json"), cfg), st
}

func starts(t *testing.T, c *Controller, game, id string) (string, string) {
	t.Helper()
	st, err := state.Load(config.DataDir())
	if err != nil {
		t.Fatal(err)
	}
	_, p, note, err := portOf(c.Config(), st, game, id, "")
	if err != nil {
		t.Fatal(err)
	}
	return p.Name, note
}

func TestMapKeepsItsFirstPort(t *testing.T) {
	c, st := portDevice(t)
	cfg := c.Config()
	setDefault := func(name string) { c.mu.Lock(); c.cfg.Settings(config.GameQuake).Port = name; c.mu.Unlock() }
	play := func(portID string, err error) {
		t.Helper()
		if got := RememberPort(c.Config(), st, "quake", "p_ad", portID, func() error { return err })(); got != err {
			t.Fatal(got)
		}
	}
	setDefault("vkQuake")
	if p, _ := starts(t, c, "quake", "p_ad"); p != "vkQuake" {
		t.Fatalf("not played: %s", p)
	}
	setDefault("Ironwail")
	play("vkquake", nil) // for that time only
	play("", errors.New("exit status 1"))
	if m := st.MapPort("quake", "p_ad"); m.First != nil {
		t.Fatalf("%+v", m.First)
	}
	play("", nil)
	setDefault("vkQuake")
	if p, note := starts(t, c, "quake", "p_ad"); p != "Ironwail" || note != "" {
		t.Fatalf("played with Ironwail: %s %q", p, note)
	}
	if p, _ := starts(t, c, "quake", ""); p != "vkQuake" {
		t.Fatalf("the game itself: %s", p)
	}
	// The player's choice, and back.
	if err := c.ChoosePort("quake", "p_ad", "vkQuake"); err != nil {
		t.Fatal(err)
	}
	st, _ = state.Load(config.DataDir())
	play("", nil)
	if p, _ := starts(t, c, "quake", "p_ad"); p != "vkQuake" || st.MapPort("quake", "p_ad").First.Key != "ironwail" {
		t.Fatalf("chosen: %s", p)
	}
	ch, err := c.PortChoice("quake", "p_ad")
	if err != nil || ch.Title != "Arcane" || ch.Chosen != "vkQuake" || ch.Auto != "Ironwail" || ch.Why == "" || len(ch.Ports) != 2 {
		t.Fatalf("%+v %v", ch, err)
	}
	// Chosen, then uninstalled: it says so and starts with what automatic gives.
	os.Remove(cfg.For("quake").Ports[1].Path)
	if p, note := starts(t, c, "quake", "p_ad"); p != "Ironwail" || !strings.Contains(note, "you chose vkQuake") {
		t.Fatalf("%s %q", p, note)
	}
	if err := c.ChoosePort("quake", "p_ad", "vkQuake"); err == nil {
		t.Error("a port that is gone")
	}
	if err := c.ChoosePort("quake", "p_ad", ""); err != nil {
		t.Fatal(err)
	}
	if p, note := starts(t, c, "quake", "p_ad"); p != "Ironwail" || note != "" {
		t.Fatalf("automatic: %s %q", p, note)
	}
}

func TestServersPortThenFirst(t *testing.T) {
	c, st := portDevice(t)
	p := st.Quake["p_ad"]
	p.Port = "vkquake"
	st.Quake["p_ad"] = p
	st.Save()
	st.ChangeMapPort("quake", "p_ad", func(m *state.MapPort) { m.First = &state.PortRef{Key: "ironwail"} })
	if got, _ := starts(t, c, "quake", "p_ad"); got != "vkQuake" {
		t.Errorf("the server's: %s", got)
	}
	c.ChoosePort("quake", "p_ad", "Ironwail")
	if got, _ := starts(t, c, "quake", "p_ad"); got != "Ironwail" {
		t.Errorf("the player's: %s", got)
	}
}

func TestDoomMapPort(t *testing.T) {
	c, _ := portDevice(t)
	if err := c.ChoosePort("doom", "p_doom", "Nugget Doom"); err != nil {
		t.Fatal(err)
	}
	if p, _ := starts(t, c, "doom", "p_doom"); p != "Nugget Doom" {
		t.Errorf("%s", p)
	}
	if err := c.ChoosePort("doom", "p_her", "Nugget Doom"); err == nil || !strings.Contains(err.Error(), "Heretic") {
		t.Errorf("Heretic in Nugget Doom: %v", err)
	}
	ch, err := c.PortChoice("doom", "p_her")
	if err != nil || ch.Auto != "UZDoom" || ch.Ports[0].Off || !ch.Ports[1].Off {
		t.Errorf("%+v %v", ch, err)
	}
	var n int
	for _, it := range c.PlayItems() {
		if it.Title == "couch-doom" || it.Title == "couch-quake" {
			t.Errorf("%+v", it)
		}
		if it.ID == "p_doom" && it.Port == "Nugget Doom" && it.Choice && it.Ready || it.Game == "quake" && it.ID == "" && it.Title == "Quake" && it.Choice {
			n++
		}
	}
	if n != 2 {
		t.Errorf("%+v", c.PlayItems())
	}
}

func TestSeedFromPlays(t *testing.T) {
	c, _ := portDevice(t)
	// Oldest first, as the log keeps them.
	data, _ := json.Marshal([]playlog.Play{
		{ID: "1", Game: "quake", PackageID: "p_ad", Title: "Arcane", Port: "Ironwail", Seconds: 900},
		{ID: "2", Game: "quake", PackageID: "p_ad", Title: "Arcane", Port: "vkQuake", Seconds: 600},
		{ID: "3", Game: "quake", PackageID: "p_ad", Title: "Arcane", Port: "Ironwail", Seconds: 2, Failed: true},
		{ID: "4", Game: "quake", Title: "Quake", Port: "couch-quake", Seconds: 900},
		{ID: "5", Game: "doom", Title: "Doom", Port: "couch-doom", Seconds: 900},
	})
	os.WriteFile(filepath.Join(config.DataDir(), "plays.json"), data, 0o644)
	if err := SeedMapPorts(loaded(t)); err != nil {
		t.Fatal(err)
	}
	if p, _ := starts(t, c, "quake", "p_ad"); p != "vkQuake" {
		t.Errorf("%s", p)
	}
	data, _ = os.ReadFile(filepath.Join(config.DataDir(), "map-ports.json"))
	var all map[string]any
	if json.Unmarshal(data, &all); len(all) != 1 {
		t.Errorf("%s", data)
	}
}

func loaded(t *testing.T) *state.State {
	t.Helper()
	st, err := state.Load(config.DataDir())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestForgetCouchDoom(t *testing.T) {
	c, st := portDevice(t)
	cfg, home := &c.cfg, os.Getenv("HOME")
	dir := filepath.Join(cfg.LibraryDir, "launchers")
	theirs := filepath.Join(home, "couch", "state")
	write := func(p, text string) { os.MkdirAll(filepath.Dir(p), 0o755); os.WriteFile(p, []byte(text), 0o644) }
	write(filepath.Join(dir, "doom-bridge.json"), `{"presets":[{"name":"My own"},{"separator":true,"name":"--- Classics ---"},{"name":"A Doom map"}]}`)
	write(filepath.Join(dir, "doom-bridge.json.bridge-1.bak"), "{}")
	write(filepath.Join(dir, "uzdoom.json"), "{}")
	write(filepath.Join(dir, "UZDoom", "options.json"), "{}")
	write(filepath.Join(dir, "notes.txt"), "the player's")
	write(filepath.Join(theirs, "settings.ini"), "[added_launchers]\nitems =\n    doomrunner|"+dir+"/uzdoom.json\n    doomrunner|/mine.json\n")
	write(filepath.Join(theirs, "descriptions.json"), `{"a.wad":{},"mine.wad":{}}`)
	save := filepath.Join(cfg.LibraryDir, "saves", "p_doom", "uzdoom", "save1.zds")
	write(save, "save")
	cfg.CouchDoomStateDir, cfg.Section = theirs, "FPS Bridge"
	st.CouchDoomKeys, st.Groups = []string{"a.wad"}, []string{"Classics"}
	st.Save()

	done, err := ForgetCouchDoom(cfg, loaded(t), c.CfgPath)
	if err != nil || !strings.Contains(done, keptPresets) {
		t.Fatalf("%q %v", done, err)
	}
	if es, _ := os.ReadDir(dir); len(es) != 1 || es[0].Name() != "notes.txt" {
		t.Errorf("left: %v", es)
	}
	ini, _ := os.ReadFile(filepath.Join(theirs, "settings.ini"))
	desc, _ := os.ReadFile(filepath.Join(theirs, "descriptions.json"))
	if strings.Contains(string(ini), dir) || !strings.Contains(string(ini), "/mine.json") || strings.Contains(string(desc), `"a.wad"`) || !strings.Contains(string(desc), "mine.wad") {
		t.Errorf("%s\n%s", ini, desc)
	}
	if _, err := os.Stat(save); err != nil {
		t.Error("a saved game is gone")
	}
	again, _ := config.Load(c.CfgPath)
	if again.CouchDoomStateDir != "" || again.Section != "" {
		t.Errorf("%+v", again)
	}
	if done, err = ForgetCouchDoom(again, loaded(t), c.CfgPath); done != "" || err != nil {
		t.Errorf("twice: %q %v", done, err)
	}
}
