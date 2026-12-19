package ctl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/config"
)

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestBaseFinder(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home") // no usual install folders below it
	quakeDir := filepath.Join(root, "Quake")
	touch(t, filepath.Join(quakeDir, "id1", "PAK0.PAK")) // found case-insensitively
	q2Dir := filepath.Join(root, "Quake2")
	touch(t, filepath.Join(q2Dir, "baseq2", "pak0.pak"))
	dukeDir := filepath.Join(root, "Duke")
	touch(t, filepath.Join(dukeDir, "DUKE3D.GRP"))

	var cfg config.Config
	cfg.Quake.BaseDir = quakeDir
	cfg.Games = map[string]*config.Quake{
		"quake2": {BaseDir: q2Dir},
		"build":  {DataDirs: map[string]string{"duke3d": dukeDir}},
	}
	f := newBaseFinder(cfg, home)
	cases := []struct {
		family, slug string
		want         bool
	}{
		{"quake", "quake", true},
		{"quake", "hipnotic", false}, // no hipnotic/pak0.pak
		{"quake2", "quake2", true},
		{"quake2", "q2xatrix", false},
		{"halflife", "halflife", false}, // no Half-Life folder set
		{"build", "duke3d", true},
		{"build", "blood", false},
		{"build", "unknown-game", true}, // not this bridge's to judge
		{"doom", "doom2", true},         // couch-doom handles IWADs
	}
	for _, c := range cases {
		if got := f.found(c.family, c.slug); got != c.want {
			t.Errorf("found(%s, %s) = %v, want %v", c.family, c.slug, got, c.want)
		}
	}

	// The answer is kept: adding the mission pack later shows after a Reload (a new finder).
	touch(t, filepath.Join(quakeDir, "hipnotic", "pak0.pak"))
	if f.found("quake", "hipnotic") {
		t.Fatal("cached answer changed within one listing")
	}
	if !newBaseFinder(cfg, home).found("quake", "hipnotic") {
		t.Fatal("a new finder does not see the added mission pack")
	}
}

func TestMarkMissingAndNote(t *testing.T) {
	cols := []LibraryCollection{
		{Collection: bmm.Collection{CollectionID: "mix", PackageIDs: []string{"a", "b", "c", "d", "e"}}},
		{Collection: bmm.Collection{CollectionID: "fine", PackageIDs: []string{"a"}}},
	}
	pkgs := map[string]bmm.ReleasedPackage{
		"a": {Family: "quake", BaseGame: "quake"},
		"b": {Family: "quake2", BaseGame: "q2xatrix"},
		"c": {Family: "quake2", BaseGame: "q2xatrix"},
		"d": {Family: "build", BaseGame: "blood"},
		"e": {Family: "quake"}, // older server: no baseGame, no note
	}
	have := map[string]bool{"quake/quake": true}
	markMissing(cols, pkgs, func(family, slug string) bool { return have[family+"/"+slug] })

	if len(cols[1].Missing) != 0 || cols[1].MissingNote("") != "" {
		t.Fatalf("fine collection = %+v", cols[1].Missing)
	}
	m := cols[0].Missing
	if len(m) != 2 || m[0].Title != "Blood" || m[0].Count != 1 || m[1].Title != "Quake II: The Reckoning" || m[1].Count != 2 {
		t.Fatalf("missing = %+v", m)
	}
	note := cols[0].MissingNote("")
	if !strings.HasPrefix(note, "Missing base game: Blood, Quake II: The Reckoning (2 packages).") {
		t.Fatalf("note = %q", note)
	}
	if got := cols[0].MissingNote("build"); !strings.Contains(got, "Blood") || strings.Contains(got, "Reckoning") {
		t.Fatalf("Build-only note = %q", got)
	}
	if got := cols[0].MissingNote("quake"); got != "" {
		t.Fatalf("Quake note = %q, want none", got)
	}
}
