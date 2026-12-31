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
	"fps-bridge/internal/runner"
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
	opts := map[string]any{
		"version": "2.0.8", "use_absolute_paths": true, "future_key": map[string]any{"keep": 12345678901234},
		"engines": map[string]any{"default_engine": "e1", "engine_list": []any{map[string]any{"id": "e1", "name": "UZDoom", "path": "/bin/uzdoom"}}},
		"IWADs":   map[string]any{"auto_update": false, "IWAD_list": []any{map[string]any{"name": "DOOM2.WAD", "path": iwadPath}}},
		"presets": []any{map[string]any{"name": "Mine", "selected_engine": "e1", "custom": true}},
	}
	b, _ := json.Marshal(opts)
	exe := filepath.Join(dir, "bin", "uzdoom")
	os.MkdirAll(filepath.Dir(exe), 0o755)
	os.WriteFile(exe, []byte("x"), 0o755)
	lib := filepath.Join(dir, "lib")
	os.MkdirAll(filepath.Join(lib, "launchers"), 0o755)
	os.WriteFile(filepath.Join(lib, "launchers", "doom-bridge.json"), b, 0o644) // as left by an import
	desc := filepath.Join(dir, "cdstate")
	os.MkdirAll(desc, 0o755)
	os.WriteFile(filepath.Join(desc, "descriptions.json"), []byte(`{"other.wad":{"title":"Keep me"}}`), 0o644)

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
	cfg := &config.Config{ServerURL: srv.URL, Token: "tok", LibraryDir: lib, IWADDir: filepath.Dir(iwadPath), Ports: []config.Port{{Name: "UZDoom", Path: exe, Family: "ZDoom"}}, CouchDoomStateDir: desc}
	cfg.ApplyDefaults()
	st, _ := state.Load(filepath.Join(dir, "data"))
	d := Deps{Cfg: cfg, Client: bmm.New(srv.URL, "tok"), State: st}
	return d, f, dir
}

func readJSON(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSyncEndToEnd(t *testing.T) {
	d, f, _ := setup(t)
	res, err := Sync(context.Background(), d, []string{"c1"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Synced != 3 || res.Skipped != 1 {
		t.Fatalf("synced=%d skipped=%d warnings=%v", res.Synced, res.Skipped, res.Warnings)
	}
	opts := readJSON(t, d.Cfg.StandalonePath())
	if opts["future_key"] == nil {
		t.Fatal("unknown key was lost")
	}
	presets := opts["presets"].([]any)
	if len(presets) != 5 { // Mine, separator, 3 bridge presets
		t.Fatalf("presets: %v", presets)
	}
	if presets[0].(map[string]any)["custom"] != true {
		t.Fatal("user preset altered")
	}
	if sep := presets[1].(map[string]any); sep["separator"] != true || sep["name"] != "--- Deck ---" {
		t.Fatalf("group separator should carry the collection name: %v", sep)
	}
	p := presets[2].(map[string]any)
	wantSaves := filepath.Join(d.Cfg.LibraryDir, "saves", "p1", "UZDoom") // one folder per source port
	if got := p["alternative_paths"].(map[string]any)["save_dir"]; got != wantSaves {
		t.Fatalf("save_dir = %v, want %s", got, wantSaves)
	}
	if st, err := os.Stat(wantSaves); err != nil || !st.IsDir() {
		t.Fatalf("save folder not created: %v", err)
	}
	if p["name"] != "Map p1" || p["selected_engine"] != runner.EngineID("UZDoom") || !strings.HasSuffix(p["selected_IWAD"].(string), "DOOM2.WAD") {
		t.Fatalf("bad preset: %v", p)
	}
	mod := p["selected_mappacks"].([]any)[0].(string)
	if b, _ := os.ReadFile(mod); string(b) != "one-one-one" {
		t.Fatalf("file content %q", b)
	}
	desc := readJSON(t, filepath.Join(d.Cfg.CouchDoomStateDir, "descriptions.json"))
	if desc["other.wad"] == nil || desc["r1.wad"].(map[string]any)["author"] != "A, B" {
		t.Fatalf("descriptions: %v", desc)
	}
	// second run is idempotent and does not re-download
	before := f.hits["/api/v1/files/f_r1"]
	d.State, _ = state.Load(filepath.Join(filepath.Dir(d.Cfg.LibraryDir), "data"))
	if _, err := Sync(context.Background(), d, []string{"c1"}); err != nil {
		t.Fatal(err)
	}
	if f.hits["/api/v1/files/f_r1"] != before {
		t.Fatal("verified file was downloaded again")
	}
	if n := len(readJSON(t, d.Cfg.StandalonePath())["presets"].([]any)); n != 5 {
		t.Fatalf("second sync changed preset count to %d", n)
	}
}

func TestTransientFailureKeepsPriorPreset(t *testing.T) {
	d, f, dir := setup(t)
	if _, err := Sync(context.Background(), d, []string{"c1"}); err != nil {
		t.Fatal(err)
	}
	d.State, _ = state.Load(filepath.Join(dir, "data"))
	f.failPkg["p1"] = true
	res, err := Sync(context.Background(), d, []string{"c1"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Synced != 2 {
		t.Fatalf("synced=%d", res.Synced)
	}
	if n := len(readJSON(t, d.Cfg.StandalonePath())["presets"].([]any)); n != 5 {
		t.Fatalf("prior preset dropped on transient failure: %d presets", n)
	}
}

func TestUnselectingRemovesPresetsAndFiles(t *testing.T) {
	d, _, dir := setup(t)
	if _, err := Sync(context.Background(), d, []string{"c1"}); err != nil {
		t.Fatal(err)
	}
	d.State, _ = state.Load(filepath.Join(dir, "data"))
	d.DeleteFiles = true
	if _, err := Sync(context.Background(), d, nil); err != nil {
		t.Fatal(err)
	}
	if n := len(readJSON(t, d.Cfg.StandalonePath())["presets"].([]any)); n != 1 { // Mine only: the emptied group and its separator are gone
		t.Fatalf("presets left: %d", n)
	}
	if _, err := os.Stat(filepath.Join(d.Cfg.LibraryDir, "releases", "r1")); err == nil {
		t.Fatal("files not removed")
	}
	desc := readJSON(t, filepath.Join(d.Cfg.CouchDoomStateDir, "descriptions.json"))
	if desc["r1.wad"] != nil || desc["other.wad"] == nil {
		t.Fatalf("descriptions: %v", desc)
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
			os.RemoveAll(filepath.Join(d.Cfg.LibraryDir, "launchers"))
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
			iwadOf := func(pkg string) string { return d.State.Packages[pkg].Preset["selected_IWAD"].(string) }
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
	if err != nil || d.State.Packages["p1"].Preset != nil || !strings.Contains(strings.Join(append(log, res.Warnings...), "\n"), "needs Heretic (HERETIC.WAD)") {
		t.Errorf("without its IWAD: %v %v %+v", err, log, res)
	}
	os.WriteFile(filepath.Join(dir, "iwads", "heretic.wad"), []byte("IWAD-own"), 0o644)
	if _, err := Sync(context.Background(), d, []string{"c1"}); err != nil || d.State.Packages["p1"].Preset["selected_IWAD"] != filepath.Join(dir, "iwads", "heretic.wad") {
		t.Errorf("the player's own: %v %v", err, d.State.Packages["p1"].Preset["selected_IWAD"])
	}
}

func TestSplitLoadOrder(t *testing.T) {
	p := []string{"a", "b", "c"}
	cases := []struct {
		isMap     []bool
		maps, mod int
		after     bool
	}{
		{[]bool{true, true, true}, 3, 0, false},
		{[]bool{false, false, false}, 0, 3, false},
		{[]bool{true, false, false}, 1, 2, false},
		{[]bool{false, false, true}, 1, 2, true},
		{[]bool{true, false, true}, 0, 3, false}, // interleaved: all in mods, order kept
	}
	for i, c := range cases {
		maps, mods, after := splitLoadOrder(p, c.isMap)
		if len(maps) != c.maps || len(mods) != c.mod || after != c.after {
			t.Errorf("case %d: maps=%v mods=%v after=%v", i, maps, mods, after)
		}
	}
}

func TestZipUnpackedAndIwadFallback(t *testing.T) {
	d, _, _ := setup(t)
	if _, err := Sync(context.Background(), d, []string{"c1"}); err != nil {
		t.Fatal(err)
	}
	presets := readJSON(t, d.Cfg.StandalonePath())["presets"].([]any)
	var p map[string]any
	for _, x := range presets {
		if m := x.(map[string]any); m["name"] == "Map p2" {
			p = m
		}
	}
	if p == nil {
		t.Fatal("preset for p2 missing")
	}
	wad := p["selected_mappacks"].([]any)[0].(string)
	if filepath.Base(wad) != "x.wad" || !strings.Contains(wad, "unpacked") {
		t.Fatalf("zip not unpacked: %s", wad)
	}
	if b, _ := os.ReadFile(wad); string(b) != "WADBYTES" {
		t.Fatalf("content %q", b)
	}
	if !strings.HasSuffix(p["selected_IWAD"].(string), "DOOM2.WAD") {
		t.Fatalf("IWAD fallback: %v", p["selected_IWAD"])
	}
	desc := readJSON(t, filepath.Join(d.Cfg.CouchDoomStateDir, "descriptions.json"))
	if desc["x.wad"] == nil {
		t.Fatalf("description should be keyed by the extracted wad: %v", desc)
	}
}

func TestSharedSavesLeavesSaveDirEmpty(t *testing.T) {
	d, _, _ := setup(t)
	d.Cfg.SharedSaves = true
	if _, err := Sync(context.Background(), d, []string{"c1"}); err != nil {
		t.Fatal(err)
	}
	p := readJSON(t, d.Cfg.StandalonePath())["presets"].([]any)[2].(map[string]any)
	if got := p["alternative_paths"].(map[string]any)["save_dir"]; got != "" {
		t.Fatalf("save_dir = %v, want empty", got)
	}
}

func TestWarnsWhenCouchDoomReadsElsewhere(t *testing.T) {
	d, _, dir := setup(t)
	d.LocateCouchDoom = func() (string, string) { return "/opt/CouchDoom", filepath.Join(dir, "elsewhere", "state") }
	res, err := Sync(context.Background(), d, []string{"c1"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range res.Warnings {
		found = found || strings.Contains(w, "reads descriptions from")
	}
	if !found {
		t.Fatalf("no warning in %v", res.Warnings)
	}
}

func TestSyncWithLaunchSettings(t *testing.T) {
	d, _, dir := setup(t)
	exe := filepath.Join(dir, "bin", "uzdoom")
	os.MkdirAll(filepath.Dir(exe), 0o755)
	os.WriteFile(exe, []byte("x"), 0o755)
	d.Cfg.Ports = []config.Port{{Name: "uzdoom", Path: exe, Family: "ZDoom", Args: "+vid_preferbackend 3", Compat: "2"}}
	d.Cfg.Launch = config.Launch{ResX: 1280, ResY: 800, Prefix: "gamemoderun", PistolStart: true}

	if _, err := Sync(context.Background(), d, []string{"c1"}); err != nil {
		t.Fatal(err)
	}
	own := readJSON(t, d.Cfg.StandalonePath())
	presets := own["presets"].([]any)
	if len(presets) != 5 { // the user's own preset, a separator and 3 synced presets
		t.Fatalf("presets: %d", len(presets))
	}
	engines := own["engines"].(map[string]any)["engine_list"].([]any)
	if len(engines) != 1 || engines[0].(map[string]any)["name"] != "uzdoom" {
		t.Fatalf("engines: %v", engines)
	}
	if got := presets[2].(map[string]any)["selected_engine"]; got != engines[0].(map[string]any)["id"] {
		t.Fatalf("preset engine %v", got)
	}
	if !strings.Contains(presets[2].(map[string]any)["additional_args"].(string), "+vid_preferbackend 3") {
		t.Fatalf("port args missing: %v", presets[2])
	}
	if own["global_options"].(map[string]any)["cmd_prefix"] != "gamemoderun" {
		t.Fatal("launch prefix not applied")
	}
	if v := own["video_options"].(map[string]any); v["resolution_x"] != float64(1280) || v["resolution_y"] != float64(800) {
		t.Fatalf("video: %v", v)
	}
	if own["gameplay_options"].(map[string]any)["pistol_start"] != true || own["compatibility_options"].(map[string]any)["compat_mode"] != float64(2) {
		t.Fatalf("gameplay/compat: %v %v", own["gameplay_options"], own["compatibility_options"])
	}
	if _, err := os.Stat(filepath.Join(d.Cfg.LibraryDir, "launchers", "uzdoom.json")); err != nil {
		t.Fatalf("per-port launcher missing: %v", err)
	}
}

func TestSyncNeedsPorts(t *testing.T) {
	d, _, _ := setup(t)
	d.Cfg.Ports = []config.Port{{Name: "gone", Path: "/nonexistent/uzdoom"}} // not available on this device
	if _, err := Sync(context.Background(), d, []string{"c1"}); err == nil || !strings.Contains(err.Error(), "source port") {
		t.Fatalf("err = %v", err)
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
