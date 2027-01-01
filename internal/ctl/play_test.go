package ctl

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fps-bridge/internal/config"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/state"
)

// fakeExe writes a script that records its arguments (one per line) in log.
func fakeExe(t *testing.T, path, log string, exit int) string {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	script := "#!/bin/sh\nfor a in \"$@\"; do echo \"$a\"; done > '" + log + "'\nexit " + string(rune('0'+exit)) + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func playSetup(t *testing.T) (config.Config, *state.State, string, string) {
	t.Helper()
	dir := t.TempDir()
	base := filepath.Join(dir, "quake")
	os.MkdirAll(filepath.Join(base, "ad"), 0o755)
	os.MkdirAll(filepath.Join(base, "soa"), 0o755)
	log := filepath.Join(dir, "args.log")
	cfg := config.Config{Quake: config.Quake{BaseDir: base, Args: "+skill 2", Ports: []quake.Port{
		{Name: "Quakespasm", Path: fakeExe(t, filepath.Join(dir, "bin", "quakespasm"), log, 0)},
		{Name: "Ironwail", Path: fakeExe(t, filepath.Join(dir, "bin", "ironwail"), log, 0)},
	}}}
	st := &state.State{Quake: map[string]state.QuakePackage{
		"pkg_ad":  {Title: "Arcane Dimensions", BaseDir: base, Gamedir: "ad", BaseGame: "quake", StartMap: "start", Files: []string{"pak0.pak"}},
		"pkg_soa": {Title: "SoA mod", BaseDir: base, Gamedir: "soa", BaseGame: "hipnotic", Files: []string{"pak0.pak"}},
	}}
	return cfg, st, dir, log
}

func runAndRead(t *testing.T, cfg config.Config, st *state.State, mod, port, home string) (string, string) {
	t.Helper()
	cmd, name, err := GamePlayCommand(cfg, st, config.GameQuake, mod, port)
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return name, ""
}

func readLog(t *testing.T, log string) string {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(b)), " ")
}

func TestQuakePlayCommand(t *testing.T) {
	cfg, st, dir, log := playSetup(t)
	base := cfg.Quake.BaseDir
	home := filepath.Join(dir, "home")

	cases := []struct {
		name, mod, port, wantName, wantArgs string
	}{
		{"mod by gamedir, default port", "ad", "", "Quakespasm", "-basedir " + base + " -game ad +skill 2 +map start"},
		{"mod by package id, mission pack, chosen port", "pkg_soa", "ironwail", "Ironwail", "-basedir " + base + " -game soa -hipnotic +skill 2"},
		{"no mod: plain Quake", "", "", "Quakespasm", "-basedir " + base + " +skill 2"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			os.Remove(log)
			name, _ := runAndRead(t, cfg, st, tc.mod, tc.port, home)
			if name != tc.wantName {
				t.Fatalf("name = %q", name)
			}
			if got := readLog(t, log); got != tc.wantArgs {
				t.Fatalf("args = %q\nwant   %q", got, tc.wantArgs)
			}
		})
	}

	for _, bad := range []struct{ mod, port string }{{"nope", ""}, {"ad", "vkquake"}} {
		if _, _, err := GamePlayCommand(cfg, st, config.GameQuake, bad.mod, bad.port); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}

func TestRunBetweenSaves(t *testing.T) {
	cfg, st, _, log := playSetup(t)
	var order []string
	syncs := func(rc int) func() int {
		return func() int { order = append(order, "sync"); return rc }
	}
	cmd, name, err := GamePlayCommand(cfg, st, config.GameQuake, "ad", "")
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if rc := RunBetweenSaves(name, cmd, func() int { order = append(order, "sync"); return 0 }, &stderr); rc != 0 {
		t.Fatalf("rc = %d %s", rc, stderr.String())
	}
	if _, err := os.Stat(log); err != nil || strings.Join(order, ",") != "sync,sync" {
		t.Fatalf("order %v, game ran: %v", order, err)
	}

	// A failing saves sync still lets the game run, but is reported.
	order = nil
	os.Remove(log)
	cmd, name, _ = GamePlayCommand(cfg, st, config.GameQuake, "ad", "")
	if rc := RunBetweenSaves(name, cmd, syncs(1), &stderr); rc != 1 {
		t.Fatal("failed sync not reported")
	}
	if _, err := os.Stat(log); err != nil || len(order) != 2 {
		t.Fatal("game did not run after a failed sync")
	}

	// A failing game: saves are still synced afterwards.
	order = nil
	fakeExe(t, cfg.Quake.Ports[0].Path, log, 3)
	cmd, name, _ = GamePlayCommand(cfg, st, config.GameQuake, "ad", "")
	if rc := RunBetweenSaves(name, cmd, syncs(0), &stderr); rc != 1 || len(order) != 2 || !strings.Contains(stderr.String(), "Quakespasm") {
		t.Fatalf("rc order=%v stderr=%q", order, stderr.String())
	}
}
