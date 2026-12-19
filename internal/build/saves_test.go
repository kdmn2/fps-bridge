package build

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// tree lists the files below dir as "rel=content".
func tree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		b, _ := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out = append(out, rel+"="+string(b))
		return nil
	})
	sort.Strings(out)
	return out
}

func eq(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("%s = %v, want %v", what, got, want)
		}
	}
}

func TestSaveSwapGivesEachPackageItsOwnSaves(t *testing.T) {
	root := t.TempDir()
	port := filepath.Join(root, "eduke32")
	opA := filepath.Join(root, "saves", "pkg_a", "EDuke32")
	opB := filepath.Join(root, "saves", "pkg_b", "EDuke32")
	hold := filepath.Join(root, "saves", "held", "EDuke32")
	exts := []string{".esv"}
	write(t, filepath.Join(port, "eduke32.cfg"), "settings")
	write(t, filepath.Join(port, "save0000.esv"), "base game")
	write(t, filepath.Join(opA, "save0000.esv"), "mod A")

	if err := BeginSaveSwap(port, exts, opA, hold); err != nil {
		t.Fatal(err)
	}
	if !SwapActive(port) {
		t.Fatal("no marker during the swap")
	}
	eq(t, "port during A", tree(t, port), ".fps-bridge-saves.json="+mustRead(t, filepath.Join(port, swapMarker)), "eduke32.cfg=settings", "save0000.esv=mod A")
	eq(t, "held", tree(t, hold), "save0000.esv=base game")

	// The game saves again, then exits.
	write(t, filepath.Join(port, "save0001.esv"), "mod A later")
	if err := EndSaveSwap(port); err != nil {
		t.Fatal(err)
	}
	eq(t, "port after A", tree(t, port), "eduke32.cfg=settings", "save0000.esv=base game")
	eq(t, "A's saves", tree(t, opA), "save0000.esv=mod A", "save0001.esv=mod A later")
	if SwapActive(port) {
		t.Fatal("marker left after the swap")
	}

	// Mod B sees none of A's saves, and nothing of the base game.
	if err := BeginSaveSwap(port, exts, opB, hold); err != nil {
		t.Fatal(err)
	}
	eq(t, "port during B", tree(t, port), ".fps-bridge-saves.json="+mustRead(t, filepath.Join(port, swapMarker)), "eduke32.cfg=settings")
	write(t, filepath.Join(port, "save0000.esv"), "mod B")

	// A crash: B's swap was never ended. The next start (A again) puts B's saves back first.
	if err := BeginSaveSwap(port, exts, opA, hold); err != nil {
		t.Fatal(err)
	}
	eq(t, "B's saves after the crash", tree(t, opB), "save0000.esv=mod B")
	if err := EndSaveSwap(port); err != nil {
		t.Fatal(err)
	}
	eq(t, "port at the end", tree(t, port), "eduke32.cfg=settings", "save0000.esv=base game")
	eq(t, "held at the end", tree(t, hold))
}

func TestSaveSwapNeverOverwrites(t *testing.T) {
	root := t.TempDir()
	port, own, hold := filepath.Join(root, "port"), filepath.Join(root, "own"), filepath.Join(root, "hold")
	write(t, filepath.Join(port, "s.esv"), "base")
	write(t, filepath.Join(hold, "s.esv"), "left over") // should not happen, but must not be lost
	if err := BeginSaveSwap(port, []string{".esv"}, own, hold); err != nil {
		t.Fatal(err)
	}
	eq(t, "held", tree(t, hold), "s (fps-bridge 1).esv=base", "s.esv=left over")
}

func TestSaveSwapWholeFolder(t *testing.T) {
	root := t.TempDir()
	port, own, hold := filepath.Join(root, "raze", "savegames"), filepath.Join(root, "own"), filepath.Join(root, "hold")
	write(t, filepath.Join(port, "duke3d", "save0001.zip"), "base")
	write(t, filepath.Join(own, "duke3d", "save0001.zip"), "mod")
	if err := BeginSaveSwap(port, nil, own, hold); err != nil {
		t.Fatal(err)
	}
	eq(t, "held", tree(t, hold), "duke3d/save0001.zip=base")
	if err := EndSaveSwap(port); err != nil {
		t.Fatal(err)
	}
	eq(t, "port", tree(t, port), "duke3d/save0001.zip=base")
	eq(t, "own", tree(t, own), "duke3d/save0001.zip=mod")
}

func mustRead(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
