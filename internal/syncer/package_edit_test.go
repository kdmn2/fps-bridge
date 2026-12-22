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
	"fps-bridge/internal/state"
)

// Editing a package on the server ("Install and start") publishes a new release of it: the next
// sync installs it over the old one and keeps what the player's game wrote. Renaming a package
// makes no release, but shows here too.
func TestPackageEditedOnTheServer(t *testing.T) {
	title, rel, gamedir, startMap := "Stroggos", "rel_1", "supstat", "supstat"
	zip := zipOf(map[string]string{"supstat/Pak9.pak": "PAK", "supstat/readme.txt": "r", "lazarus/x.cfg": "x"})
	js := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/collections", func(w http.ResponseWriter, r *http.Request) {
		js(w, map[string]any{"items": []any{map[string]any{"collectionId": "c", "name": "C", "packageIds": []string{"sup"}}}})
	})
	mux.HandleFunc("/api/v1/packages/sup", func(w http.ResponseWriter, r *http.Request) {
		js(w, map[string]any{"packageId": "sup", "family": "quake2", "title": title, "latestReleaseId": rel})
	})
	mux.HandleFunc("/api/v1/releases/", func(w http.ResponseWriter, r *http.Request) {
		js(w, map[string]any{"rootReleaseId": rel, "releaseId": rel, "version": "1", "family": "quake2",
			"layout": map[string]any{"model": "gamedir", "gamedir": gamedir, "startMap": startMap},
			"iwad":   map[string]any{"gameId": "quake2", "title": "Quake II", "baseDir": "baseq2", "identFile": "pak0.pak"},
			"loadOrder": []any{map[string]any{"position": 0, "releaseId": rel, "fileId": "f", "name": "sup.zip", "role": "mod",
				"size": len(zip), "sha256": sum(zip), "archiveRoot": "supstat"}}})
	})
	mux.HandleFunc("/api/v1/files/", func(w http.ResponseWriter, r *http.Request) { w.Write(zip) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	base := filepath.Join(dir, "q2")
	os.MkdirAll(filepath.Join(base, "baseq2"), 0o755)
	os.WriteFile(filepath.Join(base, "baseq2", "pak0.pak"), []byte("PAK0"), 0o644)
	cfg := &config.Config{ServerURL: srv.URL, Token: "tok", LibraryDir: filepath.Join(dir, "lib")}
	cfg.Settings(config.GameQuake2).BaseDir = base
	cfg.ApplyDefaults()
	st, _ := state.Load(filepath.Join(dir, "data"))
	var logs []string
	d := Deps{Cfg: cfg, Client: bmm.New(srv.URL, "tok"), State: st, Log: func(m string) { logs = append(logs, m) }}
	sync := func() string {
		t.Helper()
		logs = nil
		if res, err := SyncGameDir(context.Background(), d, "quake2", []string{"c"}); err != nil || res.Synced != 1 {
			t.Fatalf("%+v %v %q", res, err, logs)
		}
		return strings.Join(logs, "\n")
	}
	sync()
	save := filepath.Join(base, "supstat", "save", "save1", "game.ssv")
	os.MkdirAll(filepath.Dir(save), 0o755)
	os.WriteFile(save, []byte("SAVE"), 0o644)
	os.WriteFile(filepath.Join(base, "supstat", "readme.txt"), []byte("STALE"), 0o644)
	if !strings.Contains(sync(), "up to date") {
		t.Fatal("unchanged package installed again")
	}

	// A new start map.
	rel, startMap = "rel_2", "supstat1"
	if log := sync(); strings.Contains(log, "up to date") {
		t.Fatalf("the edit was not noticed: %s", log)
	}
	p := st.Quake["sup"]
	if p.StartMap != "supstat1" || p.ReleaseID != "rel_2" || read(t, filepath.Join(base, "supstat", "readme.txt")) != "r" || read(t, save) != "SAVE" {
		t.Fatalf("not overwritten, or the save is gone: %+v", p)
	}

	// Renamed only.
	title = "Stroggos Supply Station"
	if log := sync(); !strings.Contains(log, "up to date") || st.Quake["sup"].Title != title {
		t.Fatalf("rename: %q %s", st.Quake["sup"].Title, log)
	}

	// A new mod folder: the old one keeps only what the game wrote.
	rel, gamedir = "rel_3", "supply"
	sync()
	if read(t, filepath.Join(base, "supply", "pak9.pak")) != "PAK" || read(t, save) != "SAVE" {
		t.Fatal("moved install")
	}
	if _, err := os.Stat(filepath.Join(base, "supstat", "pak9.pak")); err == nil {
		t.Fatal("the old folder still has the mod")
	}
}
