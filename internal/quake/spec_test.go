package quake

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func touchFile(t *testing.T, p string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestQuake2AndHalfLifeSpecs(t *testing.T) {
	home := t.TempDir()
	q2 := filepath.Join(home, ".local/share/Steam/steamapps/common/Quake 2")
	touchFile(t, filepath.Join(q2, "baseq2", "pak0.pak"))
	touchFile(t, filepath.Join(q2, "rerelease", "baseq2", "pak0.pak"))
	hl := filepath.Join(home, ".local/share/Steam/steamapps/common/Half-Life")
	touchFile(t, filepath.Join(hl, "valve", "halflife.wad"))
	touchFile(t, filepath.Join(hl, "gearbox", "liblist.gam"))

	if got := Quake2.FindBaseDirs(home); len(got) != 2 || got[0] != q2 {
		t.Fatalf("quake2 base dirs = %v", got)
	}
	if got := HalfLife.FindBaseDirs(home); len(got) != 1 || got[0] != hl {
		t.Fatalf("halflife base dirs = %v", got)
	}
	if got := Quake1.FindBaseDirs(home); len(got) != 0 {
		t.Fatalf("quake found in %v", got)
	}

	bg, err := (&BaseGames{BaseDir: hl, Spec: &HalfLife}).FindIn("opfor", "Opposing Force", "", "", nil)
	if err != nil || bg.Folder != "gearbox" {
		t.Fatalf("opfor = %+v %v", bg, err)
	}
	if _, err := (&BaseGames{BaseDir: hl, Spec: &HalfLife}).FindIn("bshift", "Blue Shift", "", "", nil); err == nil {
		t.Fatal("bshift found without its folder")
	}
	if bg, err := (&BaseGames{BaseDir: q2, Spec: &Quake2}).FindIn("quake2", "Quake II", "", "", nil); err != nil || bg.Folder != "baseq2" {
		t.Fatalf("quake2 = %+v %v", bg, err)
	}

	yq := Port{Name: "Yamagi Quake II", Path: "/usr/bin/yquake2"}
	l := Launch{Spec: &Quake2, BaseDir: q2, Gamedir: "zaero", StartMap: "zbase1", Extra: "+set vid_fullscreen 1"}
	if got := strings.Join(l.ArgsFor(yq), " "); got != "-datadir "+q2+" +set game zaero +set vid_fullscreen 1 +map zbase1" {
		t.Fatalf("yamagi args = %s", got)
	}
	l = Launch{Spec: &Quake2, BaseDir: q2, BaseGame: "q2xatrix"}
	if got := strings.Join(l.ArgsFor(Port{Name: "Q2PRO"}), " "); got != "+set basedir "+q2+" +set game xatrix" {
		t.Fatalf("q2pro mission pack args = %s", got)
	}
	l = Launch{Spec: &HalfLife, BaseDir: hl, Gamedir: "they", StartMap: "they1"}
	if got := strings.Join(l.ArgsFor(Port{Name: SteamHalfLife}), " "); got != "-applaunch 70 -game they +map they1" {
		t.Fatalf("steam hl args = %s", got)
	}
	if got := strings.Join(l.ArgsFor(Port{Name: "Xash3D FWGS"}), " "); got != "-game they +map they1" {
		t.Fatalf("xash args = %s", got)
	}
	// Quake keeps its command line.
	if got := strings.Join((Launch{Spec: &Quake1, BaseDir: "/q", Gamedir: "ad", BaseGame: "hipnotic"}).ArgsFor(Port{}), " "); got != "-basedir /q -game ad -hipnotic" {
		t.Fatalf("quake args = %s", got)
	}
	if p := HalfLife.PortFromPath("/opt/xash3d"); p.Name != "Xash3D FWGS" {
		t.Fatalf("xash from path = %+v", p)
	}
	if SpecFor("QUAKE2") != &Quake2 || SpecFor("doom") != nil {
		t.Fatal("SpecFor")
	}
}
