package runner

import (
	"os"
	"path/filepath"
	"testing"
)

func touchExe(t *testing.T, p string, mode os.FileMode) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte("x"), mode); err != nil {
		t.Fatal(err)
	}
}

func TestScanAndAddPorts(t *testing.T) {
	home := t.TempDir()
	touchExe(t, filepath.Join(home, "Apps/gzdoom/gzdoom"), 0o755)
	touchExe(t, filepath.Join(home, "Apps/woof/Woof-14.0.AppImage"), 0o755)
	touchExe(t, filepath.Join(home, "Apps/uzdoom/uzdoom"), 0o644)           // not executable
	touchExe(t, filepath.Join(home, "Apps/dsda-doom/dsda-doom.wad"), 0o755) // wrong name
	touchExe(t, filepath.Join(home, "Apps/a/b/c/d/nugget-doom"), 0o755)     // too deep
	touchExe(t, filepath.Join(home, "Apps/Helion/Helion"), 0o755)
	touchExe(t, filepath.Join(home, "Apps/Helion/Helion.dll"), 0o755) // not the launcher
	pathDir := t.TempDir()
	touchExe(t, filepath.Join(pathDir, "dsda-doom"), 0o755)

	found := ScanPorts(home, []string{pathDir})
	names := map[string]string{}
	for _, f := range found {
		names[f.Name] = f.Family
	}
	if len(names) != 4 || names["helion"] != "PrBoom" || names["gzdoom"] != "ZDoom" || names["woof-doom"] != "MBF" || names["dsda-doom"] != "PrBoom" {
		t.Fatalf("found = %+v", found)
	}

}

func TestGuessFamilyAndIDs(t *testing.T) {
	for name, want := range map[string]string{"uzdoom": "ZDoom", "Woof-14.0.AppImage": "MBF", "crispy-doom": "ChocolateDoom", "dsda-doom": "PrBoom", "edge-classic": "EDGE", "mystery": ""} {
		if got := GuessFamily(name); got != want {
			t.Errorf("GuessFamily(%q) = %q, want %q", name, got, want)
		}
	}
	if EngineID("UZDoom") != EngineID("uzdoom") || len(EngineID("x")) != 8 {
		t.Fatal("EngineID")
	}
}

func TestListIWADs(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"DOOM2.WAD", "x.ipk3", "notes.txt", "sub.wad/y.wad"} {
		p := filepath.Join(dir, n)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, nil, 0o644)
	}
	if got := ListIWADs(dir); len(got) != 2 || got[0] != filepath.Join(dir, "DOOM2.WAD") {
		t.Errorf("%v", got)
	}
}
