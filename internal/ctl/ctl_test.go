package ctl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/config"
)

func TestCollectionsWithServerFamily(t *testing.T) {
	cols := []bmm.Collection{
		{CollectionID: "qfav", Family: "quake", PackageIDs: []string{"q1", "d1"}}, // d1 is a stray
		{CollectionID: "qempty", Family: "quake"},
		{CollectionID: "dfav", Family: "doom", PackageIDs: []string{"d1"}},
	}
	released := map[string]string{"d1": "doom", "q1": "quake"}
	var lib []string
	for _, c := range libraryCollections(cols, released, []string{config.GameDoom, config.GameQuake}) {
		lib = append(lib, c.CollectionID+":"+strings.Join(c.PackageIDs, "+"))
	}
	if got := strings.Join(lib, " "); got != "qfav:q1 qempty: dfav:d1" {
		t.Fatal(got)
	}
	lib = nil
	for _, c := range libraryCollections(cols, released, []string{config.GameDoom}) {
		lib = append(lib, c.CollectionID)
	}
	if got := strings.Join(lib, " "); got != "dfav" {
		t.Fatal("doom only:", got)
	}
}

func TestFinishLine(t *testing.T) {
	for _, c := range []struct {
		synced, skipped int
		errs            []string
		cancelled       bool
		want            string
	}{
		{14, 0, nil, false, "Done: 14 synced, all up to date."},
		{3, 1, nil, false, "Done: 3 synced, 1 skipped (see the warnings above)."},
		{2, 0, []string{"Doom: context canceled"}, true, "Cancelled after 2 synced, 0 skipped."},
		{0, 0, []string{"Doom: server unreachable"}, false, "Stopped: Doom: server unreachable"},
		{5, 1, []string{"Quake: no folder"}, false, "Not finished: 5 synced, 1 skipped. Quake: no folder"},
	} {
		if got := finishLine(c.synced, c.skipped, c.errs, c.cancelled); got != c.want {
			t.Errorf("finishLine(%+v) = %q", c, got)
		}
	}
}

func TestIsGameBaseDir(t *testing.T) {
	dir := t.TempDir()
	c := &Controller{}
	if c.IsGameBaseDir(config.GameQuake, dir) {
		t.Fatal("empty folder taken for Quake")
	}
	p := filepath.Join(dir, "Id1", "PAK0.PAK")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("PACK"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !c.IsGameBaseDir(config.GameQuake, dir) || c.IsGameBaseDir(config.GameQuake2, dir) || c.IsGameBaseDir(config.GameBuild, dir) {
		t.Fatal("wrong answer for a Quake folder")
	}
}
