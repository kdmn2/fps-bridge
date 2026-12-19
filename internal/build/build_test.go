package build

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fps-bridge/internal/quake"
)

func writeZip(t *testing.T, p string, files map[string]string) {
	t.Helper()
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for n, c := range files {
		e, _ := w.Create(n)
		e.Write([]byte(c))
	}
	w.Close()
	f.Close()
}

func TestFindDataAndInspect(t *testing.T) {
	home := t.TempDir()
	duke := filepath.Join(home, ".local/share/Steam/steamapps/common/Duke Nukem 3D/gameroot")
	os.MkdirAll(duke, 0o755)
	os.WriteFile(filepath.Join(duke, "duke3d.grp"), []byte("GRP"), 0o644)
	g := GameBySlug("duke3d")
	if got := FindData(g, "", home, nil); len(got) != 1 || got[0] != duke {
		t.Fatalf("data = %v", got)
	}
	if got := FindData(g, "", home, []string{strings.Repeat("0", 64)}); len(got) != 0 {
		t.Fatalf("untrusted data accepted: %v", got)
	}
	if got := FindData(GameBySlug("blood"), "", home, nil); len(got) != 0 {
		t.Fatalf("blood found: %v", got)
	}

	z := filepath.Join(home, "mod.zip")
	writeZip(t, z, map[string]string{"maps/e1l1.map": "m", "GAME.CON": "c", "extra/x.con": "c", "mod.def": "d"})
	c, err := Inspect(z)
	if err != nil || len(c.Maps) != 1 || c.Maps[0] != "maps/e1l1.map" || c.Con != "GAME.CON" || c.Def != "mod.def" {
		t.Fatalf("contents = %+v %v", c, err)
	}

	l := Launch{Game: g, DataDir: duke, Groups: []string{"/lib/dep.zip", z}, Map: "maps/e1l1.map", Con: "GAME.CON", Def: "mod.def"}
	if got := strings.Join(l.Args(quake.Port{Name: "EDuke32"}), " "); got != "-nosetup -j "+duke+" -gamegrp duke3d.grp -g /lib/dep.zip -g "+z+" -x GAME.CON -h mod.def -map maps/e1l1.map" {
		t.Fatalf("eduke32 args = %s", got)
	}
	if got := strings.Join(l.Args(quake.Port{Name: "Raze"}), " "); got != "-gamegrp "+filepath.Join(duke, "duke3d.grp")+" -file /lib/dep.zip -file "+z+" -map maps/e1l1.map" {
		t.Fatalf("raze args = %s", got)
	}
	if got := strings.Join((Launch{Game: GameBySlug("blood"), DataDir: "/b", Groups: []string{"/m.zip"}}).Args(quake.Port{Name: "NBlood"}), " "); got != "-nosetup -j /b -g /m.zip" {
		t.Fatalf("nblood args = %s", got)
	}
	if !g.Runs("raze") || g.Runs("NBlood") {
		t.Fatal("Runs")
	}
}
