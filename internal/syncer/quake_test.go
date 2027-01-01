package syncer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/config"
	"fps-bridge/internal/quakeinstall"
	"fps-bridge/internal/state"
)

// quakeFake serves a catalog holding one Doom map and three Quake packages: Copper (a
// dependency), a mod built on Copper, and a mission pack mod whose base game is missing.
type quakeFake struct {
	files map[string][]byte
	pak0  string // sha256 of id1/pak0.pak
	mods  map[string]map[string]any
}

func newQuakeFake(pak0 string) *quakeFake {
	f := &quakeFake{files: map[string][]byte{
		"f_copper": zipOf(map[string]string{"copper/progs.dat": "COPPER", "copper/gfx.wad": "CU-GFX", "copper/readme.txt": "x", "README.txt": "outside"}),
		"f_mymod":  zipOf(map[string]string{"progs.dat": "MYMOD", "maps/start.bsp": "START"}),
		"f_soa":    zipOf(map[string]string{"maps/x.bsp": "X"}),
		"f_d1":     []byte("DOOMWAD"),
	}, pak0: pak0}
	return f
}

func (f *quakeFake) handler() http.Handler {
	mux := http.NewServeMux()
	js := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }
	entry := func(rel, name, root string) map[string]any {
		b := f.files["f_"+rel]
		return map[string]any{"position": 0, "releaseId": rel, "fileId": "f_" + rel, "name": name, "role": "mod",
			"size": len(b), "sha256": sum(b), "archiveRoot": root}
	}
	mux.HandleFunc("/api/v1/collections", func(w http.ResponseWriter, r *http.Request) {
		js(w, map[string]any{"items": []any{
			map[string]any{"collectionId": "mixed", "name": "Mixed", "packageIds": []string{"d1", "mymod", "copper", "soa"}},
		}})
	})
	mux.HandleFunc("/api/v1/packages/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/api/v1/packages/")
		fam := "quake"
		if id == "d1" {
			fam = "doom"
		}
		js(w, map[string]any{"packageId": id, "family": fam, "title": "T " + id, "latestReleaseId": id})
	})
	quakeIwad := map[string]any{"gameId": "quake", "title": "Quake", "commercial": true, "trustedSha256": []string{f.pak0}}
	mux.HandleFunc("/api/v1/releases/", func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/releases/"), "/manifest")
		if !strings.HasSuffix(r.URL.Path, "/manifest") {
			js(w, map[string]any{"releaseId": rel, "version": "1"})
			return
		}
		switch rel {
		case "d1":
			b := f.files["f_d1"]
			js(w, map[string]any{"rootReleaseId": rel, "family": "doom", "loadOrder": []any{map[string]any{"position": 0, "releaseId": rel,
				"fileId": "f_d1", "name": "d1.wad", "role": "pwad", "size": len(b), "sha256": sum(b)}}})
		case "copper":
			js(w, map[string]any{"rootReleaseId": rel, "family": "quake", "quake": map[string]any{"gamedir": "copper", "startMap": ""},
				"iwad": quakeIwad, "loadOrder": []any{entry("copper", "copper.zip", "copper")}})
		case "mymod":
			js(w, map[string]any{"rootReleaseId": rel, "family": "quake", "quake": map[string]any{"gamedir": "mymod", "startMap": "start"},
				"iwad": quakeIwad, "loadOrder": []any{entry("copper", "copper.zip", "copper"), entry("mymod", "mymod.zip", "")}})
		case "soa":
			js(w, map[string]any{"rootReleaseId": rel, "family": "quake", "quake": map[string]any{"gamedir": "soamod"},
				"iwad":      map[string]any{"gameId": "hipnotic", "title": "Scourge of Armagon", "commercial": true, "trustedSha256": []string{sum([]byte("SOA"))}},
				"loadOrder": []any{entry("soa", "soa.zip", "")}})
		}
	})
	mux.HandleFunc("/api/v1/files/", func(w http.ResponseWriter, r *http.Request) {
		w.Write(f.files[strings.TrimPrefix(r.URL.Path, "/api/v1/files/")])
	})
	return mux
}

func quakeSetup(t *testing.T) (Deps, string) {
	t.Helper()
	dir := t.TempDir()
	base := filepath.Join(dir, "quake")
	os.MkdirAll(filepath.Join(base, "id1"), 0o755)
	os.WriteFile(filepath.Join(base, "id1", "pak0.pak"), []byte("PAK0"), 0o644)
	srv := httptest.NewServer(newQuakeFake(sum([]byte("PAK0"))).handler())
	t.Cleanup(srv.Close)
	cfg := &config.Config{ServerURL: srv.URL, Token: "tok", LibraryDir: filepath.Join(dir, "lib"), Quake: config.Quake{BaseDir: base}}
	cfg.ApplyDefaults()
	st, _ := state.Load(filepath.Join(dir, "data"))
	return Deps{Cfg: cfg, Client: bmm.New(srv.URL, "tok"), State: st}, base
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSyncQuake(t *testing.T) {
	d, base := quakeSetup(t)
	res, err := SyncGameDir(context.Background(), d, "quake", []string{"mixed"})
	if err != nil {
		t.Fatal(err)
	}
	// d1 is Doom: not counted at all. soa needs a mission pack that is not there.
	if res.Synced != 2 || res.Skipped != 1 || len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "Scourge of Armagon") {
		t.Fatalf("result %+v", res)
	}
	if got := read(t, filepath.Join(base, "mymod", "progs.dat")); got != "MYMOD" {
		t.Fatalf("mod did not win over its dependency: %q", got)
	}
	if got := read(t, filepath.Join(base, "mymod", "gfx.wad")); got != "CU-GFX" {
		t.Fatalf("dependency file missing: %q", got)
	}
	if _, err := os.Stat(filepath.Join(base, "mymod", "README.txt")); err == nil {
		t.Fatal("file outside the archive root installed")
	}
	if got := read(t, filepath.Join(base, "copper", "progs.dat")); got != "COPPER" {
		t.Fatal(got)
	}
	if got := read(t, filepath.Join(base, "id1", "pak0.pak")); got != "PAK0" {
		t.Fatal("id1 touched")
	}
	if _, err := os.Stat(filepath.Join(base, "id1", quakeinstall.Marker)); err == nil {
		t.Fatal("marker in id1")
	}
	qp := d.State.Quake["mymod"]
	if qp.Gamedir != "mymod" || qp.StartMap != "start" || qp.BaseGame != "quake" || len(qp.Files) != 4 {
		t.Fatalf("state %+v", qp)
	}
	if len(d.State.Packages) != 0 || strings.Join(d.State.QuakeSelected, ",") != "mixed" {
		t.Fatalf("state touched Doom or lost the choice: %+v", d.State)
	}

	// A save in the gamedir survives a re-sync. Nothing changed, so nothing is
	// unpacked again (the edited progs.dat stays as it is).
	os.WriteFile(filepath.Join(base, "mymod", "s0.sav"), []byte("SAVE"), 0o644)
	os.WriteFile(filepath.Join(base, "mymod", "progs.dat"), []byte("EDITED"), 0o644)
	var logs []string
	logf := d.Log
	d.Log = func(m string) { logs = append(logs, m) }
	res, err = SyncGameDir(context.Background(), d, "quake", []string{"mixed"})
	if err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(base, "mymod", "s0.sav")) != "SAVE" {
		t.Fatal("save lost")
	}
	if read(t, filepath.Join(base, "mymod", "progs.dat")) != "EDITED" || res.Synced != 2 ||
		!strings.Contains(strings.Join(logs, "\n"), "T copper: up to date") {
		t.Fatalf("unchanged release unpacked again: %+v %q", res, logs)
	}
	// A deleted file makes the next sync install the release again.
	os.Remove(filepath.Join(base, "mymod", "gfx.wad"))
	if _, err := SyncGameDir(context.Background(), d, "quake", []string{"mixed"}); err != nil {
		t.Fatal(err)
	}
	d.Log = logf
	if read(t, filepath.Join(base, "mymod", "gfx.wad")) != "CU-GFX" || read(t, filepath.Join(base, "mymod", "progs.dat")) != "MYMOD" {
		t.Fatal("missing file not restored")
	}
	if read(t, filepath.Join(base, "mymod", "s0.sav")) != "SAVE" {
		t.Fatal("save lost on reinstall")
	}

	// Unticked without "also delete": installs stay and are still remembered.
	if _, err := SyncGameDir(context.Background(), d, "quake", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, "copper", "progs.dat")); err != nil || len(d.State.Quake) != 2 {
		t.Fatal("removed without being asked")
	}
	// With it: removed, keeping the save; the download cache goes too.
	d.DeleteFiles = true
	if _, err := SyncGameDir(context.Background(), d, "quake", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, "copper")); err == nil {
		t.Fatal("copper not removed")
	}
	if read(t, filepath.Join(base, "mymod", "s0.sav")) != "SAVE" {
		t.Fatal("save deleted")
	}
	if _, err := os.Stat(filepath.Join(base, "mymod", "progs.dat")); err == nil {
		t.Fatal("installed file kept")
	}
	ents, _ := os.ReadDir(filepath.Join(d.Cfg.LibraryDir, "releases"))
	if len(ents) != 0 || len(d.State.Quake) != 0 {
		t.Fatalf("leftovers: %v %v", ents, d.State.Quake)
	}
	var names []string
	bents, _ := os.ReadDir(base)
	for _, e := range bents {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	if strings.Join(names, ",") != "id1,mymod" {
		t.Fatalf("base folder holds %v", names)
	}
}

func TestSyncQuakeRefusesForeignGamedir(t *testing.T) {
	d, base := quakeSetup(t)
	os.MkdirAll(filepath.Join(base, "copper"), 0o755)
	os.WriteFile(filepath.Join(base, "copper", "pak0.pak"), []byte("MINE"), 0o644)
	res, err := SyncGameDir(context.Background(), d, "quake", []string{"mixed"})
	if err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(base, "copper", "pak0.pak")) != "MINE" {
		t.Fatal("foreign gamedir changed")
	}
	found := false
	for _, w := range res.Warnings {
		found = found || strings.Contains(w, "not created by the bridge")
	}
	if !found || res.Synced != 1 {
		t.Fatalf("result %+v", res)
	}
}

func TestDoomSyncSkipsQuakePackages(t *testing.T) {
	d, _, _ := setup(t) // the Doom fake sends no family at all, like an older server; its tests cover that
	srv := httptest.NewServer(newQuakeFake("x").handler())
	t.Cleanup(srv.Close)
	d.Cfg.ServerURL, d.Client = srv.URL, bmm.New(srv.URL, "tok")
	res, err := Sync(context.Background(), d, []string{"mixed"})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range res.Warnings {
		if strings.Contains(w, "T ") || strings.Contains(w, "Quake") {
			t.Fatalf("warned about a Quake package: %s", w)
		}
	}
	if res.Synced != 1 || res.Skipped != 0 {
		t.Fatalf("result %+v", res)
	}
	if _, ok := d.State.Packages["d1"]; !ok || len(d.State.Packages) != 1 || len(d.State.Quake) != 0 {
		t.Fatalf("state %+v", d.State)
	}
}

func TestSyncQuakeNeedsBaseDir(t *testing.T) {
	d, _ := quakeSetup(t)
	d.Cfg.Quake.BaseDir = t.TempDir()
	if _, err := SyncGameDir(context.Background(), d, "quake", []string{"mixed"}); err == nil || !strings.Contains(err.Error(), "id1/pak0.pak") {
		t.Fatalf("err = %v", err)
	}
}
