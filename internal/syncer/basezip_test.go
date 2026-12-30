package syncer

import (
	"archive/zip"
	"bytes"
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
	"fps-bridge/internal/state"
)

func gameZip(t *testing.T, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, f := range files {
		e, err := w.Create(f)
		if err != nil {
			t.Fatal(err)
		}
		e.Write([]byte("server " + f))
	}
	w.Close()
	return b.Bytes()
}

func files(t *testing.T, root string) string {
	t.Helper()
	var out []string
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			out = append(out, rel)
		}
		return nil
	})
	sort.Strings(out)
	return strings.Join(out, " ")
}

type zipServer struct {
	*httptest.Server
	game   map[string]any
	zips   map[string][]byte
	hits   int
	broken bool // answer files with an error
}

func newZipServer(t *testing.T, slug, base, ident string) *zipServer {
	s := &zipServer{zips: map[string][]byte{}, game: map[string]any{"slug": slug, "title": strings.ToUpper(slug), "family": slug, "baseDir": base, "identFile": ident, "files": []any{}}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/basegames" {
			json.NewEncoder(w).Encode(map[string]any{"items": []any{s.game}})
			return
		}
		s.hits++
		b, ok := s.zips[strings.TrimPrefix(r.URL.Path, "/api/v1/files/")]
		if !ok || s.broken {
			w.WriteHeader(404)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *zipServer) offer(id, root, dir string, complete bool, body []byte, music ...string) {
	if music == nil {
		music = []string{}
	}
	s.zips[id] = body
	as, _ := s.game["archives"].([]any)
	s.game["archives"] = append(as, map[string]any{"fileId": id, "name": id + ".zip", "size": len(body), "sha256": sum(body),
		"root": root, "installDir": dir, "complete": complete, "music": music})
}

func zipDeps(t *testing.T, s *zipServer) (Deps, string) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	st, err := state.Load(filepath.Join(home, "data"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{ServerURL: s.URL, Token: "tok", LibraryDir: filepath.Join(home, "lib")}
	return Deps{Cfg: cfg, Client: bmm.New(s.URL, "tok"), State: st, swaps: &baseSwaps{answered: map[string]bool{}}}, home
}

// Half-Life missing: its folder comes out of the ZIP, without the player's own files, names as
// packed, one folder for "Sound" and "sound"; its music ZIP comes along without a question.
func TestMissingGameFromZip(t *testing.T) {
	s := newZipServer(t, "halflife", "valve", "halflife.wad")
	s.offer("gf_v", "Half-Life/VALVE", "valve", true, gameZip(t, "half-life/valve/halflife.wad", "Half-Life/valve/Sound/a.wav",
		"Half-Life/valve/sound/b.wav", "Half-Life/valve/SAVE/x.sav", "Half-Life/valve/config.cfg", "Half-Life/hl.sh", "Half-Life/valve/dlls/hl.so"))
	s.offer("gf_m", "", "valve/music", false, gameZip(t, "01.ogg"), "valve/music/01.ogg")
	d, home := zipDeps(t, s)
	d.AskBase = func(context.Context, BaseQuestion) bool { t.Fatal("asked"); return false }

	// A failed download leaves nothing that looks like the game.
	s.broken = true
	if root, err := ensureBaseFiles(context.Background(), d, config.GameHalfLife); err == nil || root != "" {
		t.Fatalf("broken download: %q %v", root, err)
	}
	s.broken = false
	root, err := ensureBaseFiles(context.Background(), d, config.GameHalfLife)
	if err != nil || root != filepath.Join(home, "lib", "base", "halflife") {
		t.Fatalf("root %q: %v", root, err)
	}
	if got := files(t, filepath.Join(home, "lib")); got != "base/halflife/valve/Sound/a.wav base/halflife/valve/Sound/b.wav "+
		"base/halflife/valve/dlls/hl.so base/halflife/valve/halflife.wad base/halflife/valve/music/01.ogg" {
		t.Fatalf("installed: %s", got)
	}
	d.Cfg.Settings(config.GameHalfLife).BaseDir = root
	before := s.hits
	if _, err := ensureBaseFiles(context.Background(), d, config.GameHalfLife); err != nil || s.hits != before {
		t.Fatalf("downloaded again: %v", err)
	}
}

// Quake is here without music: the player is asked, a no is remembered, a yes adds only the music
// and replaces nothing.
func TestMusicForAGameThatIsHere(t *testing.T) {
	s := newZipServer(t, "quake", "id1", "pak0.pak")
	s.offer("gf_q", "id1", "id1", true, gameZip(t, "id1/PAK0.PAK", "id1/pak1.pak", "id1/Music/Track02.ogg", "id1/Music/track03.ogg"),
		"id1/Music/Track02.ogg", "id1/Music/track03.ogg")
	d, home := zipDeps(t, s)
	quakeDir := filepath.Join(home, "Quake")
	os.MkdirAll(filepath.Join(quakeDir, "Id1", "MUSIC"), 0o755)
	os.WriteFile(filepath.Join(quakeDir, "Id1", "PAK0.PAK"), []byte("mine"), 0o644)
	d.Cfg.Settings(config.GameQuake).BaseDir = quakeDir
	run := func() {
		t.Helper()
		if root, err := ensureBaseFiles(context.Background(), d, config.GameQuake); err != nil || root != quakeDir {
			t.Fatalf("root %q: %v", root, err)
		}
	}
	run() // nobody to ask
	asked, answer := 0, false
	d.AskBase = func(_ context.Context, q BaseQuestion) bool {
		if asked++; q.Yes == "" || q.No == "" || !strings.Contains(q.Text, "2") {
			t.Errorf("question %+v", q)
		}
		return answer
	}
	run()
	run()
	if asked != 1 || s.hits != 0 || files(t, quakeDir) != "Id1/PAK0.PAK" {
		t.Fatalf("after a no: asked %d, %d downloads, %s", asked, s.hits, files(t, quakeDir))
	}
	d.State.NoMusic, answer = nil, true
	run()
	if got := files(t, quakeDir); got != "Id1/MUSIC/track02.ogg Id1/MUSIC/track03.ogg Id1/PAK0.PAK" {
		t.Fatalf("after a yes: %s", got)
	}
	if b, _ := os.ReadFile(filepath.Join(quakeDir, "Id1", "PAK0.PAK")); string(b) != "mine" {
		t.Fatal("pak0 was replaced")
	}
	run()
	if asked != 2 || s.hits != 1 {
		t.Fatalf("with music: asked %d, %d downloads", asked, s.hits)
	}
}

func TestArchiveCannotLeaveTheGame(t *testing.T) {
	s := newZipServer(t, "quake", "id1", "pak0.pak")
	s.offer("gf_q", "", "../id1", true, gameZip(t, "pak0.pak"))
	d, home := zipDeps(t, s)
	if _, err := ensureBaseFiles(context.Background(), d, config.GameQuake); err == nil {
		t.Fatal("a folder outside the game was accepted")
	}
	if fs := files(t, home); strings.Contains(fs, "pak0") {
		t.Fatal(fs)
	}
}
