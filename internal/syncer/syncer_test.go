package syncer

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

func zipOf(files map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, c := range files {
		w, _ := zw.Create(n)
		w.Write([]byte(c))
	}
	zw.Close()
	return buf.Bytes()
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

type fake struct {
	files    map[string][]byte
	latest   map[string]*string
	failPkg  map[string]bool
	hits     map[string]int
	iwadHash string
	iwad     map[string]any // the IWAD slot of r1 and r3, instead of a sold Doom II
	base     []any          // /api/v1/basegames
}

func (f *fake) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer tok" {
				w.WriteHeader(401)
				return
			}
			f.hits[r.URL.Path]++
			h(w, r)
		}
	}
	js := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/api/v1/collections", auth(func(w http.ResponseWriter, r *http.Request) {
		js(w, map[string]any{"items": []any{
			map[string]any{"collectionId": "c1", "name": "Deck", "packageIds": []string{"p1", "p2", "p3", "p4"}},
		}, "nextCursor": nil})
	}))
	mux.HandleFunc("/api/v1/packages/", auth(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/api/v1/packages/")
		if f.failPkg[id] {
			w.WriteHeader(503)
			return
		}
		rels := []any{}
		if id == "p3" { // published but never marked latest
			rels = append(rels, map[string]any{"releaseId": "r3", "version": "1.0"})
		}
		js(w, map[string]any{"packageId": id, "title": "Map " + id, "authors": []string{"A", "B"},
			"summary": "sum " + id, "description": "desc " + id, "latestReleaseId": f.latest[id], "releases": rels})
	}))
	mux.HandleFunc("/api/v1/releases/", auth(func(w http.ResponseWriter, r *http.Request) {
		rel := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/releases/"), "/manifest")
		body := f.files["f_"+rel]
		var iwad any = map[string]any{"gameId": "doom2", "title": "DOOM II", "commercial": true, "trustedSha256": []string{f.iwadHash}}
		if f.iwad != nil {
			iwad = f.iwad
		}
		name := rel + ".wad"
		if rel == "r2" { // a zip wrapping a WAD, with no IWAD named
			iwad, name = nil, "r2.zip"
		}
		js(w, map[string]any{"rootReleaseId": rel, "iwad": iwad,
			"loadOrder": []any{map[string]any{"position": 0, "releaseId": rel, "fileId": "f_" + rel, "name": name,
				"role": "pwad", "size": len(body), "sha256": sum(body)}}})
	}))
	mux.HandleFunc("/api/v1/basegames", auth(func(w http.ResponseWriter, r *http.Request) { js(w, map[string]any{"items": f.base}) }))
	mux.HandleFunc("/api/v1/files/", auth(func(w http.ResponseWriter, r *http.Request) {
		body, ok := f.files[strings.TrimPrefix(r.URL.Path, "/api/v1/files/")]
		if !ok {
			w.WriteHeader(404)
			return
		}
		w.Write(body)
	}))
	return mux
}

func setup(t *testing.T) (Deps, *fake, string) {
	t.Helper()
	dir := t.TempDir()
	iwad := []byte("IWAD-DOOM2")
	iwadPath := filepath.Join(dir, "iwads", "DOOM2.WAD")
	os.MkdirAll(filepath.Dir(iwadPath), 0o755)
	os.WriteFile(iwadPath, iwad, 0o644)
	exe := filepath.Join(dir, "bin", "uzdoom")
	os.MkdirAll(filepath.Dir(exe), 0o755)
	os.WriteFile(exe, []byte("x"), 0o755)
	lib := filepath.Join(dir, "lib")
	r1, r2 := "r1", "r2"
	f := &fake{
		files:    map[string][]byte{"f_r1": []byte("one-one-one"), "f_r2": zipOf(map[string]string{"x.wad": "WADBYTES", "x.txt": "info", "extra.wad": "e"}), "f_r3": []byte("three")},
		latest:   map[string]*string{"p1": &r1, "p2": &r2, "p3": nil, "p4": nil},
		failPkg:  map[string]bool{},
		hits:     map[string]int{},
		iwadHash: sum(iwad),
	}
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	cfg := &config.Config{ServerURL: srv.URL, Token: "tok", LibraryDir: lib, IWADDir: filepath.Dir(iwadPath), Ports: []config.Port{{Name: "UZDoom", Path: exe, Family: "ZDoom"}}}
	cfg.ApplyDefaults()
	st, _ := state.Load(filepath.Join(dir, "data"))
	d := Deps{Cfg: cfg, Client: bmm.New(srv.URL, "tok"), State: st}
	return d, f, dir
}

func TestSyncEndToEnd(t *testing.T) {
	d, f, dir := setup(t)
	d.Cfg.Ports = nil // maps are fetched before there is a port for them, as with every game
	for range 2 {
		res, err := Sync(context.Background(), d, []string{"c1"})
		if err != nil {
			t.Fatal(err)
		}
		if res.Synced != 3 || res.Skipped != 1 {
			t.Fatalf("synced=%d skipped=%d warnings=%v", res.Synced, res.Skipped, res.Warnings)
		}
		d.State, _ = state.Load(filepath.Join(dir, "data"))
	}
	p := d.State.Packages["p1"]
	if p.Title != "Map p1" || p.ReleaseID != "r1" || p.IWAD != filepath.Join(dir, "iwads", "DOOM2.WAD") || len(p.Files) != 1 {
		t.Fatalf("%+v", p)
	}
	if b, _ := os.ReadFile(p.Files[0]); string(b) != "one-one-one" {
		t.Fatalf("file content %q", b)
	}
	if n := f.hits["/api/v1/files/f_r1"]; n != 1 {
		t.Fatalf("downloaded %d times", n)
	}
	if es, _ := os.ReadDir(d.Cfg.LibraryDir); len(es) != 1 || es[0].Name() != "releases" {
		t.Errorf("in the library: %v", es)
	}
}

func TestTransientFailureKeepsTheMap(t *testing.T) {
	d, f, dir := setup(t)
	if _, err := Sync(context.Background(), d, []string{"c1"}); err != nil {
		t.Fatal(err)
	}
	d.State, _ = state.Load(filepath.Join(dir, "data"))
	f.failPkg["p1"] = true
	res, err := Sync(context.Background(), d, []string{"c1"})
	if err != nil || res.Synced != 2 || len(d.State.Packages) != 3 || len(d.State.Packages["p1"].Files) != 1 {
		t.Fatalf("%v %+v %+v", err, res, d.State.Packages)
	}
}

func TestUnselectingRemovesMapsAndFiles(t *testing.T) {
	d, _, dir := setup(t)
	if _, err := Sync(context.Background(), d, []string{"c1"}); err != nil {
		t.Fatal(err)
	}
	d.State, _ = state.Load(filepath.Join(dir, "data"))
	d.DeleteFiles = true
	if _, err := Sync(context.Background(), d, nil); err != nil || len(d.State.Packages) != 0 {
		t.Fatalf("%v %+v", err, d.State.Packages)
	}
	if _, err := os.Stat(filepath.Join(d.Cfg.LibraryDir, "releases", "r1")); err == nil {
		t.Fatal("files not removed")
	}
}

func TestMissingIWADSkipsPackage(t *testing.T) {
	d, f, _ := setup(t)
	f.iwadHash = sum([]byte("not-installed"))
	res, err := Sync(context.Background(), d, []string{"c1"})
	if err != nil {
		t.Fatal(err)
	}
	// p2 names no IWAD and falls back to DOOM2.WAD; p1 and p3 name one that is not installed
	if res.Synced != 1 || len(res.Warnings) < 2 {
		t.Fatalf("res=%+v", res)
	}
}

// IWADs the server stores are downloaded once, into the IWAD folder, only when the device has none
// that is trusted, and never over a file that is there.
func TestIWADsFromTheServer(t *testing.T) {
	for name, c := range map[string]struct {
		prepare func(t *testing.T, d Deps)
		want    string // where r1's IWAD is, below the test's folder
		again   int    // how often each of the two was downloaded
	}{
		"folder gone": {func(t *testing.T, d Deps) { os.RemoveAll(d.Cfg.IWADDir) }, "iwads/DOOM.WAD", 1},
		"no folder set": {func(t *testing.T, d Deps) {
			os.RemoveAll(d.Cfg.IWADDir)
			d.Cfg.IWADDir = ""
		}, "lib/iwads/DOOM.WAD", 1},
		"another file of that name": {func(t *testing.T, d Deps) {
			os.Remove(filepath.Join(d.Cfg.IWADDir, "DOOM2.WAD"))
			os.WriteFile(filepath.Join(d.Cfg.IWADDir, "doom.wad"), []byte("mine"), 0o644)
		}, "lib/iwads/doom1/DOOM.WAD", 1},
		"already there": {func(t *testing.T, d Deps) {
			os.WriteFile(filepath.Join(d.Cfg.IWADDir, "ultimate.wad"), []byte("IWAD-DOOM"), 0o644)
		}, "iwads/ultimate.wad", 0},
	} {
		t.Run(name, func(t *testing.T) {
			d, f, dir := setup(t)
			one, two := []byte("IWAD-DOOM"), []byte("IWAD-DOOM2")
			f.files["gf_1"], f.files["gf_2"] = one, two
			f.iwad = map[string]any{"gameId": "doom1", "title": "Doom", "commercial": false, "trustedSha256": []string{sum(one)},
				"fileId": "gf_1", "size": len(one), "sha256": sum(one), "identFile": "DOOM.WAD"}
			// p2 names no game: it gets DOOM2.WAD.
			f.base = []any{map[string]any{"slug": "doom2", "title": "Doom2", "family": "doom",
				"files": []any{map[string]any{"fileId": "gf_2", "path": "DOOM2.WAD", "size": len(two), "sha256": sum(two)}}}}
			c.prepare(t, d)
			for range 2 { // the second sync finds them
				res, err := Sync(context.Background(), d, []string{"c1"})
				if err != nil || res.Synced != 3 {
					t.Fatalf("%v %+v", err, res)
				}
			}
			iwadOf := func(pkg string) string { return d.State.Packages[pkg].IWAD }
			if got := iwadOf("p1"); got != filepath.Join(dir, c.want) || iwadOf("p3") != got {
				t.Errorf("p1 runs on %s", got)
			}
			if b, _ := os.ReadFile(iwadOf("p1")); string(b) != string(one) {
				t.Errorf("content %q", b)
			}
			if b, _ := os.ReadFile(iwadOf("p2")); string(b) != string(two) {
				t.Errorf("p2 runs on %s", iwadOf("p2"))
			}
			if n := f.hits["/api/v1/files/gf_1"]; n != c.again {
				t.Errorf("Doom downloaded %d times", n)
			}
			if n := f.hits["/api/v1/files/gf_2"]; n != c.again {
				t.Errorf("Doom II downloaded %d times", n)
			}
			if b, err := os.ReadFile(filepath.Join(dir, "iwads", "doom.wad")); err == nil && string(b) != "mine" {
				t.Error("the player's own file was replaced")
			}
		})
	}
}

// Strife brings its voices, and a game without a stored IWAD never runs on Doom II's.
func TestIWADOfAnotherGame(t *testing.T) {
	d, f, dir := setup(t)
	strife := []byte("IWAD\x02\x00\x00\x00\x0c\x00\x00\x00" + "\x0c\x00\x00\x00\x00\x00\x00\x00MAP33\x00\x00\x00" + "\x0c\x00\x00\x00\x00\x00\x00\x00ENDSTRF\x00")
	voices := []byte("PWAD-voices")
	f.files["gf_1"], f.files["gf_2"] = strife, voices
	f.base = []any{map[string]any{"slug": "strife", "title": "Strife", "family": "doom", "files": []any{
		map[string]any{"fileId": "gf_1", "path": "STRIFE1.WAD", "size": len(strife), "sha256": sum(strife)},
		map[string]any{"fileId": "gf_2", "path": "voices.wad", "size": len(voices), "sha256": sum(voices)}}}}
	f.iwad = map[string]any{"gameId": "strife", "title": "Strife", "commercial": false, "trustedSha256": []string{sum(strife)},
		"fileId": "gf_1", "size": len(strife), "sha256": sum(strife), "identFile": "STRIFE1.WAD"}
	for range 2 {
		if _, err := Sync(context.Background(), d, []string{"c1"}); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "iwads", "VOICES.WAD")); string(b) != string(voices) || f.hits["/api/v1/files/gf_2"] != 1 {
		t.Errorf("voices %q, downloaded %d times", b, f.hits["/api/v1/files/gf_2"])
	}

	d, f, dir = setup(t)
	var log []string
	d.Log = func(s string) { log = append(log, s) }
	f.iwad = map[string]any{"gameId": "heretic", "title": "Heretic", "commercial": false, "trustedSha256": []string{}, "identFile": "HERETIC.WAD"}
	res, err := Sync(context.Background(), d, []string{"c1"})
	if err != nil || d.State.Packages["p1"].IWAD != "" || !strings.Contains(strings.Join(append(log, res.Warnings...), "\n"), "needs Heretic (HERETIC.WAD)") {
		t.Errorf("without its IWAD: %v %v %+v", err, log, res)
	}
	os.WriteFile(filepath.Join(dir, "iwads", "heretic.wad"), []byte("IWAD-own"), 0o644)
	if _, err := Sync(context.Background(), d, []string{"c1"}); err != nil || d.State.Packages["p1"].IWAD != filepath.Join(dir, "iwads", "heretic.wad") {
		t.Errorf("the player's own: %v %v", err, d.State.Packages["p1"].IWAD)
	}
}

func TestZipUnpackedAndIwadFallback(t *testing.T) {
	d, _, _ := setup(t)
	if _, err := Sync(context.Background(), d, []string{"c1"}); err != nil {
		t.Fatal(err)
	}
	p := d.State.Packages["p2"]
	if len(p.Files) == 0 || filepath.Base(p.Files[0]) != "x.wad" || !strings.Contains(p.Files[0], "unpacked") {
		t.Fatalf("zip not unpacked: %+v", p)
	}
	if b, _ := os.ReadFile(p.Files[0]); string(b) != "WADBYTES" {
		t.Fatalf("content %q", b)
	}
	if !strings.HasSuffix(p.IWAD, "DOOM2.WAD") {
		t.Fatalf("IWAD fallback: %v", p.IWAD)
	}
}

func testWAD(kind string, lumps ...string) []byte {
	b := kind + string(rune(len(lumps))) + "\x00\x00\x00\x0c\x00\x00\x00"
	for _, n := range lumps {
		b += "\x0c\x00\x00\x00\x00\x00\x00\x00" + n + strings.Repeat("\x00", 8-len(n))
	}
	return []byte(b)
}

// Games chosen on their own bring their IWAD, an add-on its original's too; unticking takes them out.
func TestGamesOnTheirOwn(t *testing.T) {
	d, f, dir := setup(t)
	hexen, hexdd := testWAD("IWAD", "TITLE", "MAP01", "WINNOWR"), testWAD("PWAD", "TITLE", "MAP41", "MAP60", "CLUS1MSG")
	f.files["gf_h"], f.files["gf_d"] = hexen, hexdd
	file := func(id, name string, b []byte) []any {
		return []any{map[string]any{"fileId": id, "path": name, "size": len(b), "sha256": sum(b)}}
	}
	add := map[string]any{"slug": "hexdd", "title": "Deathkings", "family": "doom", "requires": "hexen", "files": file("gf_d", "HEXDD.WAD", hexdd)}
	f.base = []any{add, map[string]any{"slug": "hexen", "title": "Hexen", "family": "doom", "files": file("gf_h", "HEXEN.WAD", hexen)}}
	var total, got int64
	d.Total, d.Progress = func(n int64) { total = n }, func(n int64) { got += n }
	iw := filepath.Join(dir, "iwads")
	want := state.DoomGame{Title: "Deathkings", IWAD: filepath.Join(iw, "HEXDD.WAD"), BaseIWAD: filepath.Join(iw, "HEXEN.WAD")}
	res, err := Sync(context.Background(), d, []string{GameChoice("hexdd")})
	if err != nil || res.Synced != 1 || len(d.State.DoomGames) != 1 || d.State.DoomGames["hexdd"] != want {
		t.Fatalf("%v %+v %+v", err, res, d.State.DoomGames)
	}
	if total != int64(len(hexen)+len(hexdd)) || got != total {
		t.Errorf("total %d, downloaded %d", total, got)
	}
	// A package that names the add-on as its game gets the original too.
	f.iwad = map[string]any{"gameId": "hexdd", "title": "Deathkings", "trustedSha256": []string{sum(hexdd)}}
	if res, err = Sync(context.Background(), d, []string{GamesCollection, "c1"}); err != nil || len(d.State.DoomGames) != 2 {
		t.Fatalf("all games: %v %+v", err, d.State.DoomGames)
	}
	if p := d.State.Packages["p1"]; p.BaseIWAD != want.BaseIWAD {
		t.Errorf("package: %+v", p)
	}
	if f.hits["/api/v1/files/gf_h"] != 1 || f.hits["/api/v1/files/gf_d"] != 1 {
		t.Errorf("downloaded again: %v", f.hits)
	}
	// The server lost the add-on's file: what worked stays.
	f.base = nil
	if _, err = Sync(context.Background(), d, []string{GameChoice("hexdd")}); err != nil || d.State.DoomGames["hexdd"] != want {
		t.Errorf("gone from the server: %v %+v", err, d.State.DoomGames)
	}
	// Without the original anywhere it is not offered as playable.
	f.base = []any{add}
	os.Remove(want.BaseIWAD)
	d.State.DoomGames = nil
	if res, err = Sync(context.Background(), d, []string{GameChoice("hexdd")}); err != nil || len(d.State.DoomGames) != 0 ||
		!strings.Contains(strings.Join(res.Warnings, "\n"), "needs the IWAD of Hexen too") {
		t.Errorf("no original: %v %+v %+v", err, d.State.DoomGames, res)
	}
	if _, err = Sync(context.Background(), d, []string{"c1"}); err != nil || len(d.State.DoomGames) != 0 {
		t.Errorf("unticked: %v %+v", err, d.State.DoomGames)
	}
}
