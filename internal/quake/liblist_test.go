package quake

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteLiblist(t *testing.T) {
	read := func(dir string) string {
		b, _ := os.ReadFile(filepath.Join(dir, Liblist))
		return string(b)
	}
	dir := t.TempDir()
	for i := 0; i < 2; i++ {
		if err := WriteLiblist(dir, `The "Backrooms"`, "halflife", "backrooms"); err != nil {
			t.Fatal(err)
		}
	}
	want := liblistHead + "game \"The 'Backrooms'\"\nstartmap \"backrooms\"\ngamedll \"dlls\\hl.dll\"\ngamedll_linux \"dlls/hl.so\"\n"
	if got := read(dir); got != want || !IsOurLiblist(filepath.Join(dir, Liblist)) {
		t.Fatalf("got %s", got)
	}
	// Another title and base game: ours is written anew.
	if err := WriteLiblist(dir, "Ops", "opfor", ""); err != nil {
		t.Fatal(err)
	}
	if got := read(dir); got != liblistHead+"game \"Ops\"\nfallback_dir \"gearbox\"\ngamedll \"dlls\\opfor.dll\"\ngamedll_linux \"dlls/opfor.so\"\n" {
		t.Fatalf("got %s", got)
	}
	// The mod's own files win.
	for _, name := range []string{Liblist, "gameinfo.txt"} {
		dir := t.TempDir()
		os.WriteFile(filepath.Join(dir, name), []byte("mine"), 0o644)
		if err := WriteLiblist(dir, "x", "halflife", ""); err != nil {
			t.Fatal(err)
		}
		es, _ := os.ReadDir(dir)
		if b, _ := os.ReadFile(filepath.Join(dir, name)); len(es) != 1 || string(b) != "mine" {
			t.Fatalf("%s: %v %s", name, es, b)
		}
	}
	dir = t.TempDir()
	os.WriteFile(filepath.Join(dir, "LibList.gam"), []byte("game \"They\"\n"), 0o644)
	if err := WriteLiblist(dir, "x", "halflife", ""); err != nil || read(dir) != liblistHead+"game \"They\"\n" {
		t.Fatalf("other spelling: %v %s", err, read(dir))
	}
}
