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
)

func baseFilesServer(t *testing.T, files map[string][]byte, hits map[string]int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/basegames":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"items": []any{
				map[string]any{"slug": "quake", "title": "Quake", "family": "quake", "baseDir": "id1", "identFile": "pak0.pak",
					"files": []any{
						map[string]any{"fileId": "gf_0", "path": "id1/pak0.pak", "size": len(files["gf_0"]), "sha256": sum(files["gf_0"])},
						map[string]any{"fileId": "gf_1", "path": "id1/pak1.pak", "size": len(files["gf_1"]), "sha256": sum(files["gf_1"])},
						map[string]any{"fileId": "gf_x", "path": "../escape.pak", "size": 1, "sha256": sum([]byte("x"))},
					}},
				map[string]any{"slug": "quake2", "title": "Quake II", "family": "quake2", "baseDir": "baseq2", "identFile": "pak0.pak",
					"files": []any{map[string]any{"fileId": "gf_q2", "path": "baseq2/pak0.pak", "size": 3, "sha256": sum([]byte("q2!"))}}},
			}})
		case strings.HasPrefix(r.URL.Path, "/api/v1/files/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/v1/files/")
			hits[id]++
			b, ok := files[id]
			if !ok {
				w.WriteHeader(404)
				return
			}
			w.Write(b)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestEnsureBaseFilesDownloadsMissingGameOnly(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	files := map[string][]byte{"gf_0": []byte("PACK zero"), "gf_1": []byte("PACK one")}
	hits := map[string]int{}
	srv := baseFilesServer(t, files, hits)
	lib := filepath.Join(home, "lib")
	cfg := &config.Config{ServerURL: srv.URL, Token: "tok", LibraryDir: lib}
	d := Deps{Cfg: cfg, Client: bmm.New(srv.URL, "tok")}

	// No Quake on the device: its files go into <library>/base/quake, which becomes the base folder.
	root, err := ensureBaseFiles(context.Background(), d, config.GameQuake)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(lib, "base", "quake"); root != want {
		t.Fatalf("root = %q, want %q", root, want)
	}
	for name, id := range map[string]string{"pak0.pak": "gf_0", "pak1.pak": "gf_1"} {
		if b, err := os.ReadFile(filepath.Join(root, "id1", name)); err != nil || string(b) != string(files[id]) {
			t.Fatalf("%s = %q, %v", name, b, err)
		}
	}
	if _, err := os.Stat(filepath.Join(lib, "base", "escape.pak")); err == nil || hits["gf_x"] != 0 {
		t.Fatal("a path out of the base folder was followed")
	}

	// Present now: nothing is fetched again.
	cfg.Settings(config.GameQuake).BaseDir = root
	before := hits["gf_0"] + hits["gf_1"]
	if _, err := ensureBaseFiles(context.Background(), d, config.GameQuake); err != nil {
		t.Fatal(err)
	}
	if hits["gf_0"]+hits["gf_1"] != before {
		t.Fatal("files of a base game the device has were downloaded again")
	}
}

func TestEnsureBaseFilesNeverReplacesFiles(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	files := map[string][]byte{"gf_0": []byte("PACK zero"), "gf_1": []byte("PACK one")}
	srv := baseFilesServer(t, files, map[string]int{})
	// A base folder whose ID1 lacks pak0.pak but has its own PAK1.PAK (other bytes).
	basedir := filepath.Join(home, "quake")
	os.MkdirAll(filepath.Join(basedir, "ID1"), 0o755)
	os.WriteFile(filepath.Join(basedir, "ID1", "PAK1.PAK"), []byte("mine"), 0o644)
	cfg := &config.Config{ServerURL: srv.URL, Token: "tok", LibraryDir: filepath.Join(home, "lib")}
	cfg.Settings(config.GameQuake).BaseDir = basedir
	d := Deps{Cfg: cfg, Client: bmm.New(srv.URL, "tok")}
	root, err := ensureBaseFiles(context.Background(), d, config.GameQuake)
	if err != nil || root != basedir {
		t.Fatalf("root = %q, %v", root, err)
	}
	if b, _ := os.ReadFile(filepath.Join(basedir, "ID1", "PAK1.PAK")); string(b) != "mine" {
		t.Fatalf("PAK1.PAK replaced: %q", b)
	}
	if _, err := os.Stat(filepath.Join(basedir, "ID1", "pak1.pak")); err == nil {
		ents, _ := os.ReadDir(filepath.Join(basedir, "ID1"))
		if len(ents) != 2 { // case-insensitive file systems see one file
			t.Fatal("a second pak1.pak was written next to PAK1.PAK")
		}
	}
	if b, err := os.ReadFile(filepath.Join(basedir, "ID1", "pak0.pak")); err != nil || string(b) != "PACK zero" {
		t.Fatalf("pak0.pak = %q, %v (it goes into the existing ID1 folder)", b, err)
	}
}

func TestEnsureBaseFilesOldServer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	cfg := &config.Config{ServerURL: srv.URL, Token: "tok"}
	root, err := ensureBaseFiles(context.Background(), Deps{Cfg: cfg, Client: bmm.New(srv.URL, "tok")}, config.GameQuake)
	if err != nil || root != "" {
		t.Fatalf("root = %q, %v", root, err)
	}
}
