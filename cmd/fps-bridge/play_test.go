package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fps-bridge/internal/config"
	"fps-bridge/internal/playlog"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/state"
)

// What the player starts from the window is on record afterwards, with the reason when it failed.
func TestPlayIsRecorded(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, "data"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	base := filepath.Join(home, "q2")
	os.MkdirAll(filepath.Join(base, "supstat"), 0o755)
	port := filepath.Join(home, "yquake2")
	write := func(body string) { os.WriteFile(port, []byte("#!/bin/sh\n"+body), 0o755) }
	st, err := state.Load(config.DataDir())
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(config.DataDir(), 0o755)
	st.Quake["pkg_s"] = state.QuakePackage{Game: "quake2", Title: "Stroggos", ReleaseID: "rel_1", BaseDir: base, Gamedir: "supstat", StartMap: "supstat1", Files: []string{"pak9.pak"}}
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.Settings(config.GameQuake2).BaseDir = base

	if rc := playQuake(cfg, "quake2", "pkg_s", ""); rc != 1 {
		t.Fatalf("without a port: %d", rc)
	}
	l := playlog.Open(config.DataDir())
	if p := l.Failure(); p == nil || p.PackageID != "pkg_s" || !strings.Contains(p.Detail, "no Quake II source port found") {
		t.Fatalf("not started: %+v", p)
	}
	cfg.Settings(config.GameQuake2).Ports = []quake.Port{{Name: "Yamagi Quake II", Path: port}}
	write("echo \"Error: can't find maps/supstat1.bsp\"; exit 1\n")
	if rc := playQuake(cfg, "quake2", "pkg_s", ""); rc != 1 {
		t.Fatalf("crash: %d", rc)
	}
	p := l.Failure()
	if p == nil || p.Title != "Stroggos" || p.ReleaseID != "rel_1" || p.Port != "Yamagi Quake II" || !strings.Contains(p.Detail, "supstat1.bsp") ||
		!strings.Contains(strings.Join(p.Command, " "), "+map supstat1") || !strings.Contains(l.Output(p.ID), "can't find") {
		t.Fatalf("crash: %+v", p)
	}
	write("exit 0\n")
	if rc := playQuake(cfg, "quake2", "pkg_s", ""); rc != 0 || l.Failure() != nil || len(l.Plays()) != 3 {
		t.Fatalf("a good game: %d %+v", rc, l.Failure())
	}
}
