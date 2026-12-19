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
	"fps-bridge/internal/build"
	"fps-bridge/internal/config"
	"fps-bridge/internal/quake"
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
					"files": []any{map[string]any{"fileId": "gf_q2", "path": "BASEQ2/PAK0.PAK", "size": 3, "sha256": sum([]byte("q2!"))}}},
				map[string]any{"slug": "duke3d", "title": "Duke Nukem 3D", "family": "build", "identFile": "DUKE3D.GRP",
					"files": []any{map[string]any{"fileId": "gf_d", "path": "DUKE3D.GRP", "size": len(files["gf_d"]), "sha256": sum(files["gf_d"])}}},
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

func TestEnsureBuildBaseFilesUsesDataFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	files := map[string][]byte{"gf_d": []byte("KenSilverman duke")}
	hits := map[string]int{}
	srv := baseFilesServer(t, files, hits)
	lib := filepath.Join(home, "lib")
	cfg := &config.Config{ServerURL: srv.URL, Token: "tok", LibraryDir: lib}
	d := Deps{Cfg: cfg, Client: bmm.New(srv.URL, "tok")}

	set, err := ensureBuildBaseFiles(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(lib, "base", "build", "duke3d")
	if set["duke3d"] != want || len(set) != 1 {
		t.Fatalf("set = %v, want duke3d -> %s", set, want)
	}
	if b, err := os.ReadFile(filepath.Join(want, "DUKE3D.GRP")); err != nil || string(b) != string(files["gf_d"]) {
		t.Fatalf("DUKE3D.GRP = %q, %v", b, err)
	}
	// Recorded as Duke's data folder, the sync and Play find it there.
	cfg.SetDataDirs(config.GameBuild, set)
	if got := build.FindData(build.GameBySlug("duke3d"), cfg.For(config.GameBuild).DataDirs["duke3d"], home, nil); len(got) == 0 {
		t.Fatal("the downloaded data is not found through the data folder")
	}
	set, err = ensureBuildBaseFiles(context.Background(), d)
	if err != nil || len(set) != 0 || hits["gf_d"] != 1 {
		t.Fatalf("second run: set=%v err=%v hits=%d", set, err, hits["gf_d"])
	}
}

func TestEnsureBuildBaseFilesAdoptsOldBaseFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	files := map[string][]byte{"gf_d": []byte("KenSilverman duke")}
	hits := map[string]int{}
	srv := baseFilesServer(t, files, hits)
	lib := filepath.Join(home, "lib")
	old := filepath.Join(lib, "base", "build")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "duke3d.grp"), files["gf_d"], 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{ServerURL: srv.URL, Token: "tok", LibraryDir: lib}
	cfg.Settings(config.GameBuild).BaseDir = old
	d := Deps{Cfg: cfg, Client: bmm.New(srv.URL, "tok")}

	set, err := ensureBuildBaseFiles(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	if set["duke3d"] != old || hits["gf_d"] != 0 {
		t.Fatalf("set = %v, hits = %d; want the old folder used as it is", set, hits["gf_d"])
	}
}

// What the sync checks right after the download: the folder must pass as the game's base folder,
// also when the owner uploaded the files in capitals.
func TestEnsureBaseFilesMakesUsableBaseFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	files := map[string][]byte{"gf_0": []byte("PACK zero"), "gf_1": []byte("PACK one"), "gf_q2": []byte("q2!")}
	srv := baseFilesServer(t, files, map[string]int{})
	cfg := &config.Config{ServerURL: srv.URL, Token: "tok", LibraryDir: filepath.Join(home, "lib")}
	d := Deps{Cfg: cfg, Client: bmm.New(srv.URL, "tok")}
	for _, game := range []string{config.GameQuake, config.GameQuake2} {
		root, err := ensureBaseFiles(context.Background(), d, game)
		if err != nil {
			t.Fatal(err)
		}
		if !quake.SpecFor(game).IsBaseDir(root) {
			t.Fatalf("%s: %s is not accepted as the base folder", game, root)
		}
		if game == config.GameQuake2 {
			if _, err := os.Stat(filepath.Join(root, "baseq2", "pak0.pak")); err != nil {
				t.Fatalf("not stored in lowercase: %v", err)
			}
		}
	}
}
