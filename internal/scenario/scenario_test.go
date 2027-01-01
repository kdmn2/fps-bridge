package scenario

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"fps-bridge/internal/config"
	"fps-bridge/internal/ctl"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/state"
)

// ---- fake server -------------------------------------------------------------------------------

func zipOf(files map[string]string) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, body := range files {
		f, _ := w.Create(name)
		f.Write([]byte(body))
	}
	w.Close()
	return b.Bytes()
}

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// pkg is one released package of the fake catalog.
type pkg struct {
	id, family, title, baseGame string
	baseDir, identFile          string // gamedir families: the base game's folder and file
	gamedir, startMap           string // gamedir families: where the mod goes; Build: startMap is layout.startMap
	zip                         []byte
	wantMap                     string // Build: the map Play must start ("" = the menu)
	dep                         string // id of the package it needs (its files come first)
	wantArgs                    string // gamedir families and Doom: what the launch command must hold
	port                        string // preferredPort
}

// doom2 is the IWAD every device has; Doom's is sold, so the server never sends it.
const doom2 = "IWAD of Doom II"

// baseFile is one file the server offers for a base game (GET /api/v1/basegames).
type baseFile struct {
	game, family, baseDir, identFile string
	path, body                       string
}

var catalog = []pkg{
	{id: "pkg_q1", family: "quake", title: "Quake mod", baseGame: "quake", baseDir: "id1", identFile: "pak0.pak",
		gamedir: "q1mod", startMap: "start", zip: zipOf(map[string]string{"q1mod/pak0.pak": "MODPAK", "q1mod/maps/start.bsp": "MAP"})},
	// A mod no collection holds, and a map made for it: the map goes into the mod's folder and
	// the mod is pulled in.
	{id: "pkg_ad", family: "quake", title: "Arcane mod", baseGame: "quake", baseDir: "id1", identFile: "pak0.pak",
		gamedir: "ad", zip: zipOf(map[string]string{"ad/progs.dat": "AD", "ad/maps/start.bsp": "AD-START"})},
	{id: "pkg_roj", family: "quake", title: "Map for the mod", baseGame: "quake", baseDir: "id1", identFile: "pak0.pak",
		gamedir: "ad_roj1", dep: "pkg_ad", zip: zipOf(map[string]string{"maps/ad_roj1.bsp": "ROJ", "readme.txt": "r"}),
		wantArgs: "-game ad +map ad_roj1"},
	{id: "pkg_q2", family: "quake2", title: "Quake II mod", baseGame: "quake2", baseDir: "baseq2", identFile: "pak0.pak",
		gamedir: "q2mod", startMap: "base1", zip: zipOf(map[string]string{"q2mod/pak0.pak": "MODPAK", "q2mod/maps/base1.bsp": "MAP"})},
	{id: "pkg_duke", family: "build", title: "Duke map", baseGame: "duke3d", zip: zipOf(map[string]string{"maps/dukemap.map": "MAP"}),
		wantMap: "maps/dukemap.map"},
	// Two maps, neither named after the package: only the server's layout.startMap says which.
	{id: "pkg_pack", family: "build", title: "Duke pack", baseGame: "duke3d", startMap: "B/second.map",
		zip: zipOf(map[string]string{"A/first.map": "MAP", "B/second.map": "MAP"}), wantMap: "B/second.map"},
	{id: "pkg_blood", family: "build", title: "Blood map", baseGame: "blood", zip: zipOf(map[string]string{"maps/bloodmap.map": "MAP"}),
		wantMap: "maps/bloodmap.map"},
	// Doom maps start without couch-doom, which these devices do not have: with the default port, or
	// the one the server names.
	{id: "pkg_wad", family: "doom", title: "Doom map", baseGame: "doom2", zip: zipOf(map[string]string{"map.wad": "PWAD", "map.txt": "t"}),
		wantArgs: "/bin/uzdoom -iwad "},
	{id: "pkg_boom", family: "doom", title: "Boom map", baseGame: "doom2", port: "nugget-doom", zip: zipOf(map[string]string{"boom.wad": "PWAD"}),
		wantArgs: "/bin/nugget-doom -iwad "},
}

// Paths as an owner may upload them: Quake's in capitals, as on a GOG copy.
var offered = []baseFile{
	{"quake", "quake", "id1", "pak0.pak", "ID1/PAK0.PAK", "QUAKE PAK0"},
	{"quake", "quake", "id1", "pak0.pak", "id1/pak1.pak", "QUAKE PAK1"},
	{"quake2", "quake2", "baseq2", "pak0.pak", "baseq2/pak0.pak", "Q2 PAK0"},
	{"duke3d", "build", "", "DUKE3D.GRP", "DUKE3D.GRP", "DUKE GRP"},
	{"blood", "build", "", "BLOOD.RFF", "BLOOD.RFF", "BLOOD RFF"},
	{"blood", "build", "", "BLOOD.RFF", "SOUNDS.RFF", "BLOOD SOUNDS"},
}

type server struct {
	*httptest.Server
	offerBaseFiles bool     // false: a server from before /api/v1/basegames (404)
	trustQuake     []string // hashes of id1/pak0.pak the owner added

	mu       sync.Mutex
	baseHits int // base game file downloads
}

func (s *server) baseDownloads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.baseHits
}

func newServer(t *testing.T, offerBaseFiles bool) *server {
	t.Helper()
	s := &server{offerBaseFiles: offerBaseFiles}
	byID := map[string]pkg{}
	for _, p := range catalog {
		byID[p.id] = p
	}
	js := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	pkgJSON := func(p pkg) map[string]any {
		return map[string]any{"packageId": p.id, "family": p.family, "title": p.title, "latestReleaseId": "rel_" + p.id, "baseGame": p.baseGame, "preferredPort": p.port}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/collections", func(w http.ResponseWriter, r *http.Request) {
		js(w, map[string]any{"items": []any{
			map[string]any{"collectionId": "col_quake", "family": "quake", "name": "Quake", "packageIds": []string{"pkg_q1", "pkg_roj"}},
			map[string]any{"collectionId": "col_quake2", "family": "quake2", "name": "Quake II", "packageIds": []string{"pkg_q2"}},
			map[string]any{"collectionId": "col_doom", "family": "doom", "name": "Doom", "packageIds": []string{"pkg_wad", "pkg_boom"}},
			map[string]any{"collectionId": "col_build", "family": "build", "name": "Build", "packageIds": []string{"pkg_duke", "pkg_pack", "pkg_blood"}},
		}})
	})
	mux.HandleFunc("/api/v1/packages", func(w http.ResponseWriter, r *http.Request) {
		var items []any
		for _, p := range catalog {
			items = append(items, pkgJSON(p))
		}
		js(w, map[string]any{"items": items})
	})
	mux.HandleFunc("/api/v1/packages/", func(w http.ResponseWriter, r *http.Request) {
		p, ok := byID[strings.TrimPrefix(r.URL.Path, "/api/v1/packages/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		js(w, pkgJSON(p))
	})
	mux.HandleFunc("/api/v1/releases/", func(w http.ResponseWriter, r *http.Request) {
		rest := strings.TrimPrefix(r.URL.Path, "/api/v1/releases/")
		rel := strings.TrimSuffix(rest, "/manifest")
		p, ok := byID[strings.TrimPrefix(rel, "rel_")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if rest == rel {
			js(w, map[string]any{"releaseId": rel, "packageId": p.id, "version": "1"})
			return
		}
		file := map[string]any{"position": 0, "releaseId": rel, "fileId": "f_" + p.id, "name": p.id + ".zip", "role": "mod",
			"size": len(p.zip), "sha256": sum(p.zip)}
		var depFile map[string]any
		if p.dep != "" {
			dp := byID[p.dep]
			depFile = map[string]any{"position": 0, "releaseId": "rel_" + dp.id, "fileId": "f_" + dp.id, "name": dp.id + ".zip",
				"role": "mod", "size": len(dp.zip), "sha256": sum(dp.zip), "archiveRoot": dp.gamedir}
		}
		// Base games marked not commercial are served without trusted hashes.
		iwad := map[string]any{"gameId": p.baseGame, "title": p.baseGame, "commercial": false, "family": p.family}
		if p.baseGame == "quake" && len(s.trustQuake) > 0 {
			iwad["trustedSha256"] = s.trustQuake
		}
		if p.family == "doom" {
			iwad["commercial"], iwad["trustedSha256"], file["role"] = true, []string{sum([]byte(doom2))}, "pwad"
		}
		m := map[string]any{"rootReleaseId": rel, "family": p.family, "iwad": iwad, "loadOrder": []any{file}}
		if depFile != nil {
			m["loadOrder"] = []any{depFile, file}
		}
		if p.gamedir != "" {
			file["archiveRoot"] = p.gamedir
			if p.dep != "" {
				file["archiveRoot"] = "" // the map's ZIP holds maps/ at its top
			}
			iwad["baseDir"], iwad["identFile"] = p.baseDir, p.identFile
			m["layout"] = map[string]any{"model": "gamedir", "gamedir": p.gamedir, "startMap": p.startMap}
		} else {
			layout := map[string]any{"model": "loadorder"}
			if p.startMap != "" {
				layout["startMap"] = p.startMap
			}
			m["layout"] = layout
		}
		js(w, m)
	})
	mux.HandleFunc("/api/v1/basegames", func(w http.ResponseWriter, r *http.Request) {
		if !s.offerBaseFiles {
			http.NotFound(w, r)
			return
		}
		games := map[string]map[string]any{}
		var order []string
		for i, f := range offered {
			g, ok := games[f.game]
			if !ok {
				g = map[string]any{"slug": f.game, "title": f.game, "family": f.family, "baseDir": f.baseDir, "identFile": f.identFile, "files": []any{}}
				games[f.game] = g
				order = append(order, f.game)
			}
			g["files"] = append(g["files"].([]any), map[string]any{"fileId": "gf_" + string(rune('a'+i)), "path": f.path,
				"size": len(f.body), "sha256": sum([]byte(f.body))})
		}
		var items []any
		for _, slug := range order {
			items = append(items, games[slug])
		}
		js(w, map[string]any{"items": items})
	})
	mux.HandleFunc("/api/v1/files/", func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/api/v1/files/")
		if strings.HasPrefix(id, "gf_") {
			i := int(id[3] - 'a')
			if i < 0 || i >= len(offered) || !s.offerBaseFiles {
				http.NotFound(w, r)
				return
			}
			s.mu.Lock()
			s.baseHits++
			s.mu.Unlock()
			w.Write([]byte(offered[i].body))
			return
		}
		p, ok := byID[strings.TrimPrefix(id, "f_")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(p.zip)
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

// ---- device ------------------------------------------------------------------------------------

type device struct {
	home, cfgPath string
	c             *ctl.Controller
}

func fakePort(t *testing.T, path string) string {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// newDevice is an empty home with one port per game; setup may add installs to the config.
func newDevice(t *testing.T, srv *server, setup func(home string, cfg *config.Config)) *device {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))
	bin := filepath.Join(home, "bin")
	cfg := &config.Config{ServerURL: srv.URL, Token: "tok", LibraryDir: filepath.Join(home, "library")}
	cfg.Settings(config.GameQuake).Ports = []quake.Port{{Name: "Quakespasm", Path: fakePort(t, filepath.Join(bin, "quakespasm"))}}
	cfg.Settings(config.GameQuake2).Ports = []quake.Port{{Name: "Yamagi Quake II", Path: fakePort(t, filepath.Join(bin, "yquake2"))}}
	cfg.Settings(config.GameBuild).Ports = []quake.Port{
		{Name: "EDuke32", Path: fakePort(t, filepath.Join(bin, "eduke32"))},
		{Name: "NBlood", Path: fakePort(t, filepath.Join(bin, "nblood"))},
	}
	cfg.IWADDir = filepath.Join(home, "iwads")
	os.MkdirAll(cfg.IWADDir, 0o755)
	os.WriteFile(filepath.Join(cfg.IWADDir, "DOOM2.WAD"), []byte(doom2), 0o644)
	cfg.Ports = []config.Port{
		{Name: "nugget-doom", Family: "MBF", Path: fakePort(t, filepath.Join(bin, "nugget-doom")), ConfigDir: filepath.Join(home, ".local/share/nugget-doom")},
		{Name: "uzdoom", Family: "ZDoom", Path: fakePort(t, filepath.Join(bin, "uzdoom")), ConfigDir: filepath.Join(home, ".config/uzdoom")},
	}
	if setup != nil {
		setup(home, cfg)
	}
	cfg.ApplyDefaults()
	cfgPath := config.DefaultPath()
	if err := cfg.Save(cfgPath); err != nil {
		t.Fatal(err)
	}
	return &device{home: home, cfgPath: cfgPath, c: ctl.New(cfgPath, cfg)}
}

// syncAll ticks every collection in the library and syncs it the way the window does.
func (d *device) syncAll(t *testing.T) ctl.Job {
	t.Helper()
	j, asked := d.syncAnswering(t, false)
	if len(asked) > 0 {
		t.Fatalf("the sync asked %q", asked)
	}
	return j
}

// syncAnswering is syncAll with the player's answer to what the sync asks, and what it asked.
func (d *device) syncAnswering(t *testing.T, yes bool) (ctl.Job, []string) {
	t.Helper()
	var asked []string
	cols, err := d.c.Library(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var sel []string
	for _, col := range cols {
		if !col.Other {
			sel = append(sel, col.CollectionID)
		}
	}
	if len(sel) == 0 {
		t.Fatal("the library shows no collections")
	}
	if err := d.c.StartLibrary(sel, cols, "", false); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		j := d.c.Job()
		if j.Finished {
			last := j.Log[len(j.Log)-1]
			if !strings.HasPrefix(last, "Done: ") && !strings.HasPrefix(last, "Stopped: ") && !strings.HasPrefix(last, "Not finished: ") {
				t.Errorf("the log ends with %q", last)
			}
			return j, asked
		}
		if j.Ask != nil {
			asked = append(asked, j.Ask.Text)
			d.c.Answer(yes)
		}
		if time.Now().After(deadline) {
			t.Fatalf("sync did not finish; log:\n%s", strings.Join(j.Log, "\n"))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// saved is the config as a fresh start of fps-bridge reads it back.
func (d *device) saved(t *testing.T) config.Config {
	t.Helper()
	cfg, err := config.Load(d.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	return *cfg
}

// requireReady checks, from the saved settings, that every package of the catalog is downloaded,
// shows no missing base game, is ready in the Play list and gets a launch command.
func (d *device) requireReady(t *testing.T, j ctl.Job) {
	t.Helper()
	log := strings.Join(j.Log, "\n")
	if strings.Contains(log, "couch-doom") {
		t.Errorf("the sync talks about couch-doom, which is not here:\n%s", log)
	}
	if j.Error != "" || j.Synced != len(catalog) || j.Skipped != 0 {
		t.Fatalf("sync: synced %d, skipped %d, error %q; log:\n%s", j.Synced, j.Skipped, j.Error, log)
	}
	cfg := d.saved(t)
	fresh := ctl.New(d.cfgPath, &cfg)
	cols, err := fresh.Library(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, col := range cols {
		if note := col.MissingNote(""); note != "" {
			t.Errorf("collection %s still notes a missing base game: %s", col.Name, note)
		}
		for _, it := range col.Items {
			if !it.Downloaded {
				t.Errorf("%s is not shown as downloaded", it.Title)
			}
		}
	}
	ready := map[string]bool{}
	for _, it := range fresh.PlayItems() {
		if it.ID == "" {
			continue
		}
		if !it.Ready {
			t.Errorf("Play list: %s (%s) is not ready: %s", it.Title, it.Game, it.Problem)
		}
		ready[it.ID] = it.Ready
	}
	st, err := state.Load(config.DataDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range catalog {
		if _, ok := ready[p.id]; !ok {
			t.Errorf("Play list has no %s", p.title)
		}
		var args []string
		if p.family == config.GameBuild {
			cmd, _, err := ctl.BuildPlayCommand(cfg, st, p.id, "", "", d.home)
			if err != nil {
				t.Errorf("%s: %v", p.title, err)
				continue
			}
			args = cmd.Args
		} else if p.family == config.GameDoom {
			cmd, _, err := ctl.DoomPlayCommand(cfg, st, p.id, "")
			if err != nil {
				t.Errorf("%s: %v", p.title, err)
				continue
			}
			args = cmd.Args
			for _, a := range args[1:] {
				if strings.HasPrefix(a, "/") && !strings.Contains(a, "/saves/") {
					if _, err := os.Stat(a); err != nil {
						t.Errorf("%s: loads %s: %v", p.title, a, err)
					}
				}
			}
			if !strings.Contains(strings.Join(args, " "), ".wad -save") {
				t.Errorf("%s: %q", p.title, args)
			}
		} else {
			cmd, _, err := ctl.GamePlayCommand(cfg, st, p.family, p.id, "")
			if err != nil {
				t.Errorf("%s: %v", p.title, err)
				continue
			}
			args = cmd.Args
		}
		if !strings.Contains(strings.Join(args, " "), p.id+".zip") && p.family == config.GameBuild {
			t.Errorf("%s: the launch command does not load the package: %q", p.title, args)
		}
		if p.family == config.GameBuild {
			got := ""
			for i := range args {
				if args[i] == "-map" && i+1 < len(args) {
					got = args[i+1]
				}
			}
			if got != p.wantMap {
				t.Errorf("%s: starts map %q, want %q (%q)", p.title, got, p.wantMap, args)
			}
		}
		if p.wantArgs != "" && !strings.Contains(strings.Join(args, " "), p.wantArgs) {
			t.Errorf("%s: the launch command %q does not hold %q", p.title, args, p.wantArgs)
		}
		if p.gamedir != "" && !strings.Contains(strings.Join(args, " "), p.gamedir) {
			t.Errorf("%s: the launch command does not start the mod: %q", p.title, args)
		}
	}
}

// filesUnder lists the files below dir with their contents, for "nothing was touched" checks.
func filesUnder(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			b, _ := os.ReadFile(p)
			out[p] = string(b)
		}
		return nil
	})
	return out
}

// ---- scenarios ---------------------------------------------------------------------------------

// A device with none of the games: the free base games' files come from the server, land where
// each game's sync and ports look, and everything is playable after a restart.
func TestFreshDeviceGetsBaseGamesFromServer(t *testing.T) {
	srv := newServer(t, true)
	d := newDevice(t, srv, nil)
	d.requireReady(t, d.syncAll(t))
	if n := srv.baseDownloads(); n != len(offered) {
		t.Fatalf("%d base game files downloaded, want %d", n, len(offered))
	}
	cfg := d.saved(t)
	// Quake-family ports on Linux open lowercase names.
	q := cfg.For(config.GameQuake).BaseDir
	for _, f := range []string{"id1/pak0.pak", "id1/pak1.pak"} {
		if _, err := os.Stat(filepath.Join(q, f)); err != nil {
			t.Errorf("Quake: %s not stored in lowercase: %v", f, err)
		}
	}
	for _, slug := range []string{"duke3d", "blood"} {
		if cfg.For(config.GameBuild).DataDirs[slug] == "" {
			t.Errorf("Build: no data folder saved for %s", slug)
		}
	}

	// Syncing again downloads nothing more.
	d.requireReady(t, d.syncAll(t))
	if n := srv.baseDownloads(); n != len(offered) {
		t.Fatalf("second sync downloaded base game files again (%d in all)", n)
	}
}

// A device that has every game installed: nothing is downloaded and the installs are untouched
// (apart from the mods' own new gamedirs beside the Quake base folders).
func TestOwnInstallsAreLeftAlone(t *testing.T) {
	srv := newServer(t, true)
	var q1, q2, duke, blood string
	d := newDevice(t, srv, func(home string, cfg *config.Config) {
		q1, q2 = filepath.Join(home, "games", "Quake"), filepath.Join(home, "games", "Quake 2")
		duke, blood = filepath.Join(home, "games", "Duke"), filepath.Join(home, "games", "Blood")
		for path, body := range map[string]string{
			filepath.Join(q1, "id1", "PAK0.PAK"): "MY QUAKE", filepath.Join(q2, "baseq2", "pak0.pak"): "MY Q2",
			filepath.Join(duke, "duke3d.grp"): "MY DUKE", filepath.Join(blood, "BLOOD.RFF"): "MY BLOOD",
		} {
			os.MkdirAll(filepath.Dir(path), 0o755)
			os.WriteFile(path, []byte(body), 0o644)
		}
		cfg.Settings(config.GameQuake).BaseDir = q1
		cfg.Settings(config.GameQuake2).BaseDir = q2
		cfg.Settings(config.GameBuild).DataDirs = map[string]string{"duke3d": duke, "blood": blood}
	})
	before := map[string]map[string]string{}
	for _, dir := range []string{filepath.Join(q1, "id1"), filepath.Join(q2, "baseq2"), duke, blood} {
		before[dir] = filesUnder(t, dir)
	}
	d.requireReady(t, d.syncAll(t))
	if n := srv.baseDownloads(); n != 0 {
		t.Fatalf("%d base game files downloaded onto a device that has the games", n)
	}
	for dir, files := range before {
		after := filesUnder(t, dir)
		if len(after) != len(files) {
			t.Errorf("%s: %d files before, %d after", dir, len(files), len(after))
		}
		for p, body := range files {
			if after[p] != body {
				t.Errorf("%s was changed", p)
			}
		}
	}
	cfg := d.saved(t)
	if cfg.For(config.GameQuake).BaseDir != q1 || cfg.For(config.GameBuild).DataDirs["duke3d"] != duke {
		t.Error("the configured install folders were changed")
	}
}

// A Quake install the bridge finds by itself (Steam) is used, with no base folder set.
func TestDetectedInstallIsUsed(t *testing.T) {
	srv := newServer(t, true)
	var steamQuake string
	d := newDevice(t, srv, func(home string, cfg *config.Config) {
		steamQuake = filepath.Join(home, ".local", "share", "Steam", "steamapps", "common", "Quake")
		os.MkdirAll(filepath.Join(steamQuake, "id1"), 0o755)
		os.WriteFile(filepath.Join(steamQuake, "id1", "PAK0.PAK"), []byte("STEAM QUAKE"), 0o644)
	})
	d.requireReady(t, d.syncAll(t))
	if got := d.saved(t).For(config.GameQuake).BaseDir; got != steamQuake {
		t.Fatalf("Quake base folder = %q, want the Steam install %q", got, steamQuake)
	}
	if _, err := os.Stat(filepath.Join(steamQuake, "id1", "pak1.pak")); err == nil {
		t.Fatal("a file was added to the found install, which has the game")
	}
}

// A server from before base game files (no /api/v1/basegames) still syncs a device that has the
// games.
func TestOldServerWithoutBaseGames(t *testing.T) {
	srv := newServer(t, false)
	d := newDevice(t, srv, func(home string, cfg *config.Config) {
		q1, q2 := filepath.Join(home, "q1"), filepath.Join(home, "q2")
		duke, blood := filepath.Join(home, "duke"), filepath.Join(home, "blood")
		for path, body := range map[string]string{
			filepath.Join(q1, "id1", "pak0.pak"): "Q", filepath.Join(q2, "baseq2", "pak0.pak"): "Q2",
			filepath.Join(duke, "DUKE3D.GRP"): "D", filepath.Join(blood, "BLOOD.RFF"): "B",
		} {
			os.MkdirAll(filepath.Dir(path), 0o755)
			os.WriteFile(path, []byte(body), 0o644)
		}
		cfg.Settings(config.GameQuake).BaseDir = q1
		cfg.Settings(config.GameQuake2).BaseDir = q2
		cfg.Settings(config.GameBuild).DataDirs = map[string]string{"duke3d": duke, "blood": blood}
	})
	d.requireReady(t, d.syncAll(t))
}

// "Check installed files on every sync": off, a release already installed is trusted; on, a
// damaged Build ZIP is downloaded again and a changed Quake mod file restored, while a file the
// player added to the mod folder stays.
func TestVerifyFilesRepairsInstalls(t *testing.T) {
	srv := newServer(t, true)
	d := newDevice(t, srv, nil)
	d.requireReady(t, d.syncAll(t))
	cfg := d.saved(t)

	var duke []byte
	for _, p := range catalog {
		if p.id == "pkg_duke" {
			duke = p.zip
		}
	}
	zipPath := filepath.Join(cfg.LibraryDir, "releases", "rel_pkg_duke", "pkg_duke.zip")
	mod := filepath.Join(cfg.For(config.GameQuake).BaseDir, "q1mod")
	bsp, mine := filepath.Join(mod, "maps", "start.bsp"), filepath.Join(mod, "player.cfg")
	if b, err := os.ReadFile(zipPath); err != nil || !bytes.Equal(b, duke) {
		t.Fatalf("Build ZIP not where expected: %v", err)
	}
	damage := func() {
		os.WriteFile(zipPath, bytes.Repeat([]byte{'x'}, len(duke)), 0o644)
		os.WriteFile(bsp, []byte("BAD"), 0o644)
		os.WriteFile(mine, []byte("mine"), 0o644)
	}
	damage()
	d.syncAll(t)
	if b, _ := os.ReadFile(zipPath); bytes.Equal(b, duke) {
		t.Fatal("setting off: the Build ZIP was checked anyway")
	}
	if b, _ := os.ReadFile(bsp); string(b) != "BAD" {
		t.Fatal("setting off: the Quake mod was installed again")
	}

	if err := d.c.Update(func(c *config.Config) { c.VerifyFiles = true }); err != nil {
		t.Fatal(err)
	}
	d.requireReady(t, d.syncAll(t))
	if b, _ := os.ReadFile(zipPath); !bytes.Equal(b, duke) {
		t.Error("setting on: the damaged Build ZIP was not downloaded again")
	}
	if b, _ := os.ReadFile(bsp); string(b) != "MAP" {
		t.Errorf("setting on: Quake map is %q, want the release's", b)
	}
	if b, _ := os.ReadFile(mine); string(b) != "mine" {
		t.Error("setting on: the player's own file in the mod folder was not kept")
	}
}

// The device's own PAK0.PAK is a version no map accepts, and the server offers one they do: the
// sync asks once. "No" changes nothing; "yes" puts the server's file in its place under the same
// name and keeps the old one.
func TestWrongPakIsReplacedOnlyWhenAgreed(t *testing.T) {
	srv := newServer(t, true)
	srv.trustQuake = []string{strings.Repeat("ab", 32), sum([]byte("QUAKE PAK0"))}
	var id1 string
	d := newDevice(t, srv, func(home string, cfg *config.Config) {
		id1 = filepath.Join(home, "games", "Quake", "Id1")
		os.MkdirAll(id1, 0o755)
		os.WriteFile(filepath.Join(id1, "PAK0.PAK"), []byte("SHAREWARE"), 0o644)
		os.WriteFile(filepath.Join(id1, "PAK1.PAK"), []byte("MY PAK1"), 0o644)
		cfg.Settings(config.GameQuake).BaseDir = filepath.Dir(id1)
	})
	before := filesUnder(t, id1)

	j, asked := d.syncAnswering(t, false)
	if len(asked) != 1 || !strings.Contains(asked[0], "PAK0.PAK.old") {
		t.Fatalf("asked %q, want one question", asked)
	}
	if after := filesUnder(t, id1); !maps.Equal(before, after) {
		t.Fatalf("answered no, but the folder holds %v", after)
	}
	if log := strings.Join(j.Log, "\n"); j.Skipped != 2 || !strings.Contains(log, "Download it") {
		t.Fatalf("skipped %d; log:\n%s", j.Skipped, log)
	}

	j, asked = d.syncAnswering(t, true)
	if len(asked) != 1 {
		t.Fatalf("asked %q, want one question", asked)
	}
	d.requireReady(t, j)
	want := map[string]string{filepath.Join(id1, "PAK0.PAK"): "QUAKE PAK0", filepath.Join(id1, "PAK0.PAK.old"): "SHAREWARE",
		filepath.Join(id1, "PAK1.PAK"): "MY PAK1"}
	if after := filesUnder(t, id1); !maps.Equal(want, after) {
		t.Fatalf("after yes the folder holds %v", after)
	}
	d.requireReady(t, d.syncAll(t)) // nothing left to ask
}

// Without a fitting version on the server there is nothing to ask, and a cancelled sync does not
// wait for an answer.
func TestWrongPakWithoutOffer(t *testing.T) {
	for _, offers := range []bool{true, false} {
		srv := newServer(t, offers)
		srv.trustQuake = []string{strings.Repeat("ab", 32)}
		d := newDevice(t, srv, func(home string, cfg *config.Config) {
			dir := filepath.Join(home, "q")
			os.MkdirAll(filepath.Join(dir, "id1"), 0o755)
			os.WriteFile(filepath.Join(dir, "id1", "pak0.pak"), []byte("OTHER"), 0o644)
			cfg.Settings(config.GameQuake).BaseDir = dir
		})
		if j := d.syncAll(t); !strings.Contains(strings.Join(j.Log, "\n"), "does not list") {
			t.Errorf("offers %v: log:\n%s", offers, strings.Join(j.Log, "\n"))
		}
		if !offers {
			continue
		}
		srv.trustQuake = append(srv.trustQuake, sum([]byte("QUAKE PAK0")))
		cols, err := d.c.Library(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if err := d.c.StartLibrary([]string{"col_quake"}, cols, "", false); err != nil {
			t.Fatal(err)
		}
		for d.c.Job().Ask == nil && !d.c.Job().Finished {
			time.Sleep(5 * time.Millisecond)
		}
		d.c.Cancel()
		for i := 0; !d.c.Job().Finished; i++ {
			if i > 1000 {
				t.Fatal("a cancelled sync still waits for the answer")
			}
			time.Sleep(5 * time.Millisecond)
		}
		if d.c.Job().Ask != nil || d.c.Answer(true) {
			t.Error("the question outlived the sync")
		}
	}
}
