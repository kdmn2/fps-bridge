package config

import (
	"os"
	"path/filepath"
	"testing"

	"fps-bridge/internal/quake"
)

func TestParseEnv(t *testing.T) {
	m := ParseEnv("A=1 B=two  junk =x C=")
	if len(m) != 3 || m["A"] != "1" || m["B"] != "two" || m["C"] != "" {
		t.Fatalf("%v", m)
	}
}

func TestStandalonePathAndPorts(t *testing.T) {
	c := Config{LibraryDir: "/lib"}
	if c.StandalonePath() != filepath.Join("/lib", "launchers", "doom-bridge.json") {
		t.Fatal(c.StandalonePath())
	}
	c.Ports = []Port{{Name: "UZDoom"}}
	if c.PortByName("uzdoom") == nil || c.PortByName("nope") != nil {
		t.Fatal("PortByName")
	}
}

func TestSaveDir(t *testing.T) {
	home, _ := os.UserHomeDir()
	c := Config{LibraryDir: "/lib"}
	for tmpl, want := range map[string]string{
		"":                           "/lib/saves/p1/uz",
		"/data/saves":                "/data/saves/p1/uz",
		"~/g/saves/<package>/<port>": home + "/g/saves/p1/uz",
		"/s/<port>/<package>":        "/s/uz/p1",
		"/s/<package>":               "/s/p1",
	} {
		c.SavesDir = tmpl
		if got := c.SaveDir("p1", "uz"); got != want {
			t.Errorf("%q: got %s, want %s", tmpl, got, want)
		}
	}
	c.SavesDir = "/s/<package>/<port>"
	if got := c.SaveDir("p1", ""); got != "/s/p1/default" {
		t.Errorf("no port: %s", got)
	}
}

func TestMigrateLegacyDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	oldCfg := filepath.Join(home, ".config", "doom-bridge")
	oldData := filepath.Join(home, ".local", "share", "doom-bridge")
	os.MkdirAll(oldCfg, 0o700)
	os.MkdirAll(oldData, 0o755)
	os.WriteFile(filepath.Join(oldCfg, "config.json"), []byte(`{"serverUrl":"http://x"}`), 0o600)

	if moved := MigrateLegacyDirs(); len(moved) != 2 {
		t.Fatalf("moved = %v", moved)
	}
	if _, err := os.Stat(DefaultPath()); err != nil {
		t.Fatalf("config not at %s: %v", DefaultPath(), err)
	}
	if _, err := os.Stat(DataDir()); err != nil {
		t.Fatal(err)
	}
	if moved := MigrateLegacyDirs(); len(moved) != 0 {
		t.Fatalf("second run moved %v", moved)
	}
}

func TestCloneSharesNoGameSettings(t *testing.T) {
	var a Config
	a.Settings(GameQuake2).BaseDir = "/q2"
	a.Settings(GameBuild).DataDirs = map[string]string{"duke3d": "/d"}
	b := a.Clone()
	b.Settings(GameQuake2).BaseDir = "/other"
	b.Settings(GameBuild).DataDirs["duke3d"] = "/x"
	b.Settings(GameHalfLife).BaseDir = "/hl"
	if a.For(GameQuake2).BaseDir != "/q2" || a.For(GameBuild).DataDirs["duke3d"] != "/d" || a.Games[GameHalfLife] != nil {
		t.Fatalf("clone changed the original: %+v", a.Games)
	}
}

func TestVkQuake2MovesToQuake2(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	c := &Config{}
	c.Settings(GameQuake).Ports = []quake.Port{{Name: "Ironwail", Path: "/x/ironwail"}, {Name: "vkQuake", Path: "/x/vkquake2.AppImage"}}
	c.Settings(GameQuake).Port = "vkQuake (AppImage)"
	c.ApplyDefaults()
	c.ApplyDefaults()
	q1, q2 := c.For(GameQuake), c.For(GameQuake2)
	if len(q1.Ports) != 1 || q1.Ports[0].Name != "Ironwail" || q1.Port != "" {
		t.Errorf("Quake: %+v", q1)
	}
	if len(q2.Ports) != 1 || q2.Ports[0] != (quake.Port{Name: quake.VkQuake2, Path: "/x/vkquake2.AppImage"}) {
		t.Errorf("Quake II: %+v", q2)
	}
}
