package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGameOfIWAD(t *testing.T) {
	dir := t.TempDir()
	iwad := func(name string, lumps ...string) string {
		var l []string
		for _, n := range lumps {
			l = append(l, n, "")
		}
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, append([]byte("I"), wad(l...)[1:]...), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, c := range []struct {
		file, title string
		plays       string // of uzdoom, nugget-doom, helion, dsda-doom, eternity
	}{
		{iwad("DOOM2.WAD", "MAP01"), "", "uzdoom nugget-doom helion dsda-doom eternity"},
		{iwad("renamed.wad", "E1M1", "TITLE", "MUS_E1M1"), "Heretic", "uzdoom dsda-doom eternity"},
		{iwad("hexen.wad", "MAP01", "TITLE", "WINNOWR"), "Hexen", "uzdoom dsda-doom"},
		{iwad("STRIFE1.WAD", "MAP33", "ENDSTRF"), "Strife", "uzdoom"},
		{iwad("REKKRSA.wad", "E1M1"), "REKKR", "uzdoom nugget-doom dsda-doom eternity"},
		{iwad("hacx.wad", "MAP01", "HACX-R"), "HacX", "uzdoom nugget-doom dsda-doom eternity"},
		{iwad("harm1.wad", "MAP01", "0HAWK01", "0CARA3"), "Harmony", "uzdoom"},
		{filepath.Join(dir, "gone.wad"), "", "uzdoom nugget-doom helion dsda-doom eternity"},
	} {
		g := GameOfIWAD(c.file)
		var plays []string
		for _, p := range []string{"uzdoom", "nugget-doom", "helion", "dsda-doom", "eternity"} {
			k, _ := KnownPort("", p)
			if g.Plays(k.Name, k.Family) {
				plays = append(plays, p)
			}
		}
		if got := strings.Join(plays, " "); g.Title != c.title || got != c.plays {
			t.Errorf("%s: %+v, played by %s", c.file, g, got)
		}
	}
}

func TestHexenScriptsAreItsOwn(t *testing.T) {
	f := filepath.Join(t.TempDir(), "h.wad")
	os.WriteFile(f, wad("MAP01", "", "BEHAVIOR", strings.Repeat("x", 100)), 0o644)
	for range 2 {
		if !NeedsZDoom([]string{f}, "") || NeedsZDoom([]string{f}, EngineHexen) {
			t.Error("a script needs ZDoom in Doom, and only there")
		}
	}
}

// The 2025 re-release's hexen.wad also has the names Deathkings is told by.
func TestHexenBeforeDeathkings(t *testing.T) {
	wad := func(lumps ...string) string {
		b := "IWAD" + string(rune(len(lumps))) + "\x00\x00\x00\x0c\x00\x00\x00"
		for _, n := range lumps {
			b += "\x0c\x00\x00\x00\x00\x00\x00\x00" + n + strings.Repeat("\x00", 8-len(n))
		}
		p := filepath.Join(t.TempDir(), "x.wad")
		if err := os.WriteFile(p, []byte(b), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if g := GameOfIWAD(wad("TITLE", "MAP01", "WINNOWR", "MAP60", "CLUS1MSG")); g.Title != "Hexen" {
		t.Errorf("hexen: %+v", g)
	}
	if g := GameOfIWAD(wad("TITLE", "MAP41", "MAP60", "CLUS1MSG")); g.Needs() != "Hexen" {
		t.Errorf("deathkings: %+v", g)
	}
}
