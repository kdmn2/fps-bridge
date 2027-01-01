package syncer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/config"
	"fps-bridge/internal/quakeinstall"
	"fps-bridge/internal/state"
)

// addonFake serves Arcane Dimensions-like "ad" and packages built on it: two map add-ons (roj,
// mar), one whose map has the name of one of ad's (clash) and one with game code of its own
// (big). oldServer hides whose release a release is, as servers before packageId did.
type addonFake struct {
	files     map[string][]byte
	pak0      string
	oldServer bool
	cols      map[string][]string
}

func newAddonFake(pak0 string) *addonFake {
	return &addonFake{pak0: pak0, files: map[string][]byte{
		"ad":    zipOf(map[string]string{"ad/progs.dat": "AD", "ad/maps/start.bsp": "AD-START"}),
		"roj":   zipOf(map[string]string{"maps/ad_roj1.bsp": "ROJ", "maps/ad_roj1.lit": "LIT", "readme.txt": "r"}),
		"mar":   zipOf(map[string]string{"mar/maps/ad_mar.bsp": "MAR", "mar/mar.txt": "m"}),
		"clash": zipOf(map[string]string{"maps/start.bsp": "CLASH"}),
		"big":   zipOf(map[string]string{"progs.dat": "BIG", "maps/big.bsp": "BIGMAP"}),
	}, cols: map[string][]string{"maps": {"roj", "mar", "clash", "big"}}}
}

func (f *addonFake) handler() http.Handler {
	mux := http.NewServeMux()
	js := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }
	entry := func(rel, root string) map[string]any {
		b := f.files[rel]
		return map[string]any{"position": 0, "releaseId": "rel_" + rel, "fileId": "f_" + rel, "name": rel + ".zip", "role": "mod",
			"size": len(b), "sha256": sum(b), "archiveRoot": root}
	}
	iwad := map[string]any{"gameId": "quake", "title": "Quake", "commercial": true, "trustedSha256": []string{f.pak0}}
	gamedir := map[string]string{"ad": "ad", "roj": "ad_roj1", "mar": "ad_mar", "clash": "clashmap", "big": "bigmod"}
	start := map[string]string{"mar": "ad_mar"}
	roots := map[string]string{"ad": "ad", "mar": "mar"}
	mux.HandleFunc("/api/v1/collections", func(w http.ResponseWriter, r *http.Request) {
		var items []any
		for id, pkgs := range f.cols {
			items = append(items, map[string]any{"collectionId": id, "name": id, "packageIds": pkgs})
		}
		js(w, map[string]any{"items": items})
	})
	mux.HandleFunc("/api/v1/packages/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/api/v1/packages/")
		js(w, map[string]any{"packageId": id, "family": "quake", "title": "T " + id, "latestReleaseId": "rel_" + id})
	})
	mux.HandleFunc("/api/v1/releases/", func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/releases/"), "/manifest")
		id := strings.TrimPrefix(rel, "rel_")
		if !strings.HasSuffix(r.URL.Path, "/manifest") {
			out := map[string]any{"releaseId": rel, "version": "1"}
			if !f.oldServer {
				out["packageId"] = id
			}
			js(w, out)
			return
		}
		lo := []any{}
		if id != "ad" {
			lo = append(lo, entry("ad", "ad"))
		}
		lo = append(lo, entry(id, roots[id]))
		js(w, map[string]any{"rootReleaseId": rel, "family": "quake", "quake": map[string]any{"gamedir": gamedir[id], "startMap": start[id]},
			"iwad": iwad, "loadOrder": lo})
	})
	mux.HandleFunc("/api/v1/files/", func(w http.ResponseWriter, r *http.Request) {
		w.Write(f.files[strings.TrimPrefix(r.URL.Path, "/api/v1/files/f_")])
	})
	return mux
}

func addonSetup(t *testing.T) (Deps, string, *addonFake) {
	t.Helper()
	dir := t.TempDir()
	base := filepath.Join(dir, "quake")
	os.MkdirAll(filepath.Join(base, "id1"), 0o755)
	os.WriteFile(filepath.Join(base, "id1", "pak0.pak"), []byte("PAK0"), 0o644)
	f := newAddonFake(sum([]byte("PAK0")))
	srv := httptest.NewServer(f.handler())
	t.Cleanup(srv.Close)
	cfg := &config.Config{ServerURL: srv.URL, Token: "tok", LibraryDir: filepath.Join(dir, "lib"), Quake: config.Quake{BaseDir: base}}
	cfg.ApplyDefaults()
	st, _ := state.Load(filepath.Join(dir, "data"))
	return Deps{Cfg: cfg, Client: bmm.New(srv.URL, "tok"), State: st}, base, f
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func TestAddonsShareTheirModsFolder(t *testing.T) {
	d, base, f := addonSetup(t)
	var log []string
	d.Log = func(m string) { log = append(log, m) }
	res, err := SyncGameDir(context.Background(), d, "quake", []string{"maps"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Synced != 5 || res.Skipped != 0 {
		t.Fatalf("result %+v\n%s", res, strings.Join(log, "\n"))
	}
	ad := filepath.Join(base, "ad")
	if read(t, filepath.Join(ad, "progs.dat")) != "AD" || read(t, filepath.Join(ad, "maps", "ad_roj1.bsp")) != "ROJ" ||
		read(t, filepath.Join(ad, "maps", "ad_mar.bsp")) != "MAR" {
		t.Fatal("add-ons not in the mod's folder")
	}
	if exists(filepath.Join(base, "ad_roj1")) || exists(filepath.Join(base, "ad_mar")) || exists(filepath.Join(ad, "readme.txt")) {
		t.Fatal("add-on folder or readme made")
	}
	// The clashing map and the mod with game code get folders of their own, holding the mod.
	if read(t, filepath.Join(base, "clashmap", "maps", "start.bsp")) != "CLASH" || read(t, filepath.Join(base, "clashmap", "progs.dat")) != "AD" {
		t.Fatal("clashing add-on not in a folder of its own")
	}
	if read(t, filepath.Join(base, "bigmod", "progs.dat")) != "BIG" || read(t, filepath.Join(ad, "maps", "start.bsp")) != "AD-START" {
		t.Fatal("mod with code wrong, or the mod's map replaced")
	}
	roj, mar, adp := d.State.Quake["roj"], d.State.Quake["mar"], d.State.Quake["ad"]
	if roj.AddonOf != "ad" || roj.Gamedir != "ad" || roj.StartMap != "ad_roj1" || mar.StartMap != "ad_mar" || adp.AddonOf != "" || adp.Gamedir != "ad" {
		t.Fatalf("state roj %+v mar %+v ad %+v", roj, mar, adp)
	}
	if d.State.Quake["clash"].AddonOf != "" || d.State.Quake["clash"].Gamedir != "clashmap" {
		t.Fatalf("clash state %+v", d.State.Quake["clash"])
	}
	if !strings.Contains(strings.Join(log, "\n"), "needed by") {
		t.Fatalf("pulled-in mod not logged:\n%s", strings.Join(log, "\n"))
	}

	// Nothing changed: everything is up to date.
	log = nil
	if res, err = SyncGameDir(context.Background(), d, "quake", []string{"maps"}); err != nil || res.Synced != 5 {
		t.Fatalf("%+v %v", res, err)
	}
	if n := strings.Count(strings.Join(log, "\n"), "up to date"); n != 5 {
		t.Fatalf("%d up to date:\n%s", n, strings.Join(log, "\n"))
	}

	// One add-on unticked: its map goes, the mod and the other add-on stay.
	os.WriteFile(filepath.Join(ad, "s0.sav"), []byte("SAVE"), 0o644)
	d.DeleteFiles = true
	f.cols["less"] = []string{"mar"}
	if _, err = SyncGameDir(context.Background(), d, "quake", []string{"less"}); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(ad, "maps", "ad_roj1.bsp")) || !exists(filepath.Join(ad, "maps", "ad_mar.bsp")) || !exists(filepath.Join(ad, "progs.dat")) {
		t.Fatal("removing one add-on")
	}
	if exists(filepath.Join(base, "clashmap")) || exists(filepath.Join(base, "bigmod")) {
		t.Fatal("unticked mods left")
	}

	// Nothing ticked: the add-on goes, then the mod; the save stays.
	if _, err = SyncGameDir(context.Background(), d, "quake", nil); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(ad, "maps", "ad_mar.bsp")) || exists(filepath.Join(ad, "progs.dat")) || read(t, filepath.Join(ad, "s0.sav")) != "SAVE" {
		t.Fatal("removing everything")
	}
	if len(d.State.Quake) != 0 {
		t.Fatalf("state left %+v", d.State.Quake)
	}
}

// An install made in a folder of its own (an older server, or before the dependency was
// recorded) moves into the mod's folder once the server says whose release the mod is.
func TestOwnFolderInstallMovesIntoTheMod(t *testing.T) {
	d, base, f := addonSetup(t)
	d.DeleteFiles = true
	f.oldServer = true
	f.cols = map[string][]string{"one": {"roj"}}
	if _, err := SyncGameDir(context.Background(), d, "quake", []string{"one"}); err != nil {
		t.Fatal(err)
	}
	own := filepath.Join(base, "ad_roj1")
	if read(t, filepath.Join(own, "maps", "ad_roj1.bsp")) != "ROJ" || read(t, filepath.Join(own, "progs.dat")) != "AD" {
		t.Fatal("old server: not in a folder of its own")
	}
	os.WriteFile(filepath.Join(own, "s0.sav"), []byte("SAVE"), 0o644)
	f.oldServer = false
	if _, err := SyncGameDir(context.Background(), d, "quake", []string{"one"}); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(base, "ad", "maps", "ad_roj1.bsp")) != "ROJ" || exists(filepath.Join(own, "progs.dat")) {
		t.Fatal("not moved into the mod's folder")
	}
	if read(t, filepath.Join(own, "s0.sav")) != "SAVE" {
		t.Fatal("the save in the old folder was lost")
	}
	if _, _, ok := quakeinstall.AddonInstalled(base, "ad", "roj"); !ok {
		t.Fatal("no add-on marker")
	}
}
