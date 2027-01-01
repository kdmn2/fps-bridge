package quake

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// The usual folder is enough when it is right: mods carry big paks of the same name.
func TestBaseGamesHashOnlyWhatIsNeeded(t *testing.T) {
	base := t.TempDir()
	for _, d := range []string{"ad", "id1", "zz"} {
		os.MkdirAll(filepath.Join(base, d), 0o755)
		os.WriteFile(filepath.Join(base, d, "pak0.pak"), []byte(d), 0o644)
	}
	hash := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	x := &BaseGames{BaseDir: base, Spec: &Quake1}
	if g, err := x.FindIn("quake", "Quake", "", "", []string{hash("id1")}); err != nil || g.Folder != "id1" || len(x.sums) != 1 {
		t.Errorf("%+v %v, hashed %v", g, err, x.sums)
	}
	if g, err := x.FindIn("quake", "Quake", "", "", []string{hash("zz")}); err != nil || g.Folder != "zz" {
		t.Errorf("in another folder: %+v %v", g, err)
	}
	os.WriteFile(filepath.Join(base, "id1", "pak0.pak"), []byte("new"), 0o644)
	x.Rescan()
	if g, err := x.FindIn("quake", "Quake", "", "", []string{hash("new")}); err != nil || g.Folder != "id1" {
		t.Errorf("replaced: %+v %v", g, err)
	}
}
