package savesync

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/config"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/state"
)

// fakeServer mimics the server's version rules for several devices.
type fakeServer struct {
	files map[string]*fakeFile // device|scope|path
}
type fakeFile struct {
	data    []byte
	version int64
}

func newFake() *fakeServer { return &fakeServer{files: map[string]*fakeFile{}} }

func (f *fakeServer) List(_ context.Context, device string) ([]bmm.SaveItem, error) {
	var out []bmm.SaveItem
	for k, v := range f.files {
		dev, rest, _ := strings.Cut(k, "|")
		if dev != device {
			continue
		}
		scope, path, _ := strings.Cut(rest, "|")
		out = append(out, bmm.SaveItem{Scope: scope, Path: path, SHA256: hashBytes(v.data), Version: v.version, ModifiedAt: time.Now().UTC().Format(time.RFC3339)})
	}
	return out, nil
}
func (f *fakeServer) Get(_ context.Context, device, scope, path string) ([]byte, error) {
	if v, ok := f.files[device+"|"+scope+"|"+path]; ok {
		return v.data, nil
	}
	return nil, &bmm.APIError{Status: 404}
}
func (f *fakeServer) Put(_ context.Context, device, scope, path string, data []byte, _ time.Time, ifVersion int64) (int64, error) {
	k := device + "|" + scope + "|" + path
	cur, ok := f.files[k]
	switch {
	case !ok && ifVersion == 0:
		f.files[k] = &fakeFile{data, 1}
		return 1, nil
	case ok && ifVersion == cur.version:
		cur.data, cur.version = data, cur.version+1
		return cur.version, nil
	}
	return 0, bmm.ErrPrecondition
}

func setup(t *testing.T, device string) (Deps, string) {
	t.Helper()
	root := t.TempDir()
	cfg := &config.Config{DeviceID: device, SaveSpace: "device", LibraryDir: root, SavesDir: filepath.Join(root, "saves"),
		Ports: []config.Port{{Name: "UZDoom", ConfigDir: filepath.Join(root, "uzdoom")}}}
	st := &state.State{Packages: map[string]state.Package{"pkg_1": {}}}
	return Deps{Cfg: cfg, State: st}, root
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSyncLifecycle(t *testing.T) {
	srv := newFake()
	d, root := setup(t, "steamdeck")
	d.API = srv
	save := filepath.Join(root, "saves", "pkg_1", "UZDoom", "save01.zds")
	ini := filepath.Join(root, "uzdoom", "uzdoom.ini")
	write(t, save, "save-v1")
	write(t, ini, "ini-v1")
	write(t, filepath.Join(root, "uzdoom", "notes.txt"), "not synced")

	res, err := Sync(context.Background(), d)
	if err != nil || res.Uploaded != 2 || len(srv.files) != 2 {
		t.Fatalf("first sync: %+v %v files=%d", res, err, len(srv.files))
	}
	if _, ok := srv.files["steamdeck|package/pkg_1|uzdoom/save01.zds"]; !ok {
		t.Fatalf("keys: %v", srv.files)
	}

	// Nothing changed: nothing transferred.
	if res, _ = Sync(context.Background(), d); res.Uploaded+res.Downloaded+res.Conflicts != 0 {
		t.Fatalf("idle sync: %+v", res)
	}

	// Local change uploads and bumps the version.
	write(t, save, "save-v2")
	if res, _ = Sync(context.Background(), d); res.Uploaded != 1 || srv.files["steamdeck|package/pkg_1|uzdoom/save01.zds"].version != 2 {
		t.Fatalf("local change: %+v", res)
	}

	// Server-only change (say, restored from a revision) downloads.
	srv.files["steamdeck|package/pkg_1|uzdoom/save01.zds"].data = []byte("from-server")
	srv.files["steamdeck|package/pkg_1|uzdoom/save01.zds"].version++
	if res, _ = Sync(context.Background(), d); res.Downloaded != 1 || read(t, save) != "from-server" {
		t.Fatalf("server change: %+v %q", res, read(t, save))
	}

	// Deleting locally never deletes on the server, and is not re-downloaded.
	os.Remove(save)
	if res, _ = Sync(context.Background(), d); res.Downloaded != 0 || len(srv.files) != 2 {
		t.Fatalf("local delete: %+v", res)
	}
	if _, err := os.Stat(save); err == nil {
		t.Fatal("deleted file came back")
	}
}

func TestConflictKeepsBothAndResolves(t *testing.T) {
	srv := newFake()
	d, root := setup(t, "steamdeck")
	d.API = srv
	save := filepath.Join(root, "saves", "pkg_1", "UZDoom", "save01.zds")
	write(t, save, "base")
	if _, err := Sync(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	k := "steamdeck|package/pkg_1|uzdoom/save01.zds"
	srv.files[k].data = []byte("server-edit")
	srv.files[k].version++
	write(t, save, "local-edit")

	res, err := Sync(context.Background(), d)
	if err != nil || res.Conflicts != 1 || len(res.Warnings) != 1 {
		t.Fatalf("conflict: %+v %v", res, err)
	}
	if read(t, save) != "local-edit" {
		t.Fatal("local file was overwritten")
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(save), "save01.conflict-steamdeck-*.zds"))
	if len(matches) != 1 || read(t, matches[0]) != "server-edit" {
		t.Fatalf("conflict copy: %v", matches)
	}
	// While the copy exists, nothing more is created and nothing is uploaded.
	if res, _ = Sync(context.Background(), d); res.Conflicts != 1 || res.Uploaded != 0 {
		t.Fatalf("second sync: %+v", res)
	}
	if m2, _ := filepath.Glob(filepath.Join(filepath.Dir(save), "*.conflict-*")); len(m2) != 1 {
		t.Fatalf("conflict copies multiplied: %v", m2)
	}
	// The conflict copy itself is never uploaded.
	for key := range srv.files {
		if strings.Contains(key, "conflict") {
			t.Fatalf("conflict copy uploaded: %s", key)
		}
	}
	// Deleting the copy means "keep my file": it is uploaded.
	os.Remove(matches[0])
	if res, _ = Sync(context.Background(), d); res.Uploaded != 1 || string(srv.files[k].data) != "local-edit" {
		t.Fatalf("resolve: %+v %q", res, srv.files[k].data)
	}
}

func TestPullFromAnotherDevice(t *testing.T) {
	srv := newFake()
	a, aroot := setup(t, "desktop")
	a.API = srv
	write(t, filepath.Join(aroot, "saves", "pkg_1", "UZDoom", "save01.zds"), "desktop-save")
	write(t, filepath.Join(aroot, "uzdoom", "uzdoom.ini"), "desktop-ini")
	if _, err := Sync(context.Background(), a); err != nil {
		t.Fatal(err)
	}

	b, broot := setup(t, "steamdeck")
	b.API = srv
	mine := filepath.Join(broot, "saves", "pkg_1", "UZDoom", "save01.zds")
	write(t, mine, "deck-save")
	if _, err := Sync(context.Background(), b); err != nil {
		t.Fatal(err)
	}
	res, err := Pull(context.Background(), b, "desktop")
	if err != nil || res.Downloaded != 2 {
		t.Fatalf("pull: %+v %v", res, err)
	}
	if read(t, mine) != "desktop-save" {
		t.Fatalf("pulled content = %q", read(t, mine))
	}
	if m, _ := filepath.Glob(mine[:len(mine)-4] + ".before-pull-*.zds"); len(m) != 1 || read(t, m[0]) != "deck-save" {
		t.Fatalf("local copy not kept: %v", m)
	}
	// The source device is untouched, and the next sync uploads under this device.
	if string(srv.files["desktop|package/pkg_1|uzdoom/save01.zds"].data) != "desktop-save" {
		t.Fatal("source device changed")
	}
	res, _ = Sync(context.Background(), b)
	if res.Conflicts != 0 || string(srv.files["steamdeck|package/pkg_1|uzdoom/save01.zds"].data) != "desktop-save" {
		t.Fatalf("post-pull sync: %+v", res)
	}
	if _, err := Pull(context.Background(), b, "steamdeck"); err == nil {
		t.Fatal("pulling from itself must fail")
	}
}

func TestResolveRejectsEscapes(t *testing.T) {
	d, _ := setup(t, "x")
	ts := targets(d.Cfg, d.State, "")
	for _, p := range []string{"uzdoom/../../etc/passwd", "/abs", "uzdoom/a\\b", "a/b/c/d/e"} {
		if resolve(ts, "package/pkg_1", p) != "" {
			t.Fatalf("resolved %q", p)
		}
	}
	if resolve(ts, "engine/uzdoom", "sub/uzdoom.ini") != "" {
		t.Fatal("config scope must be top-level only")
	}
}

func TestCheckReportsDirectionWithoutChangingAnything(t *testing.T) {
	srv := newFake()
	d, root := setup(t, "steamdeck")
	d.API = srv
	save := filepath.Join(root, "saves", "pkg_1", "UZDoom", "save01.zds")
	write(t, save, "v1")
	ctx := context.Background()

	p, err := Check(ctx, d)
	if err != nil || p.ToUpload != 1 || p.ToDownload != 0 || p.Conflicts != 0 || len(srv.files) != 0 || len(d.State.Saves) != 0 {
		t.Fatalf("new local file: %+v %v", p, err)
	}
	if _, err := Sync(ctx, d); err != nil {
		t.Fatal(err)
	}
	if p, _ = Check(ctx, d); !p.None() {
		t.Fatalf("in sync but %+v", p)
	}
	srv.files["steamdeck|package/pkg_1|uzdoom/save01.zds"].data = []byte("server")
	srv.files["steamdeck|package/pkg_1|uzdoom/save01.zds"].version++
	if p, _ = Check(ctx, d); p.ToDownload != 1 || p.ToUpload != 0 {
		t.Fatalf("server change: %+v", p)
	}
	write(t, save, "local")
	if p, _ = Check(ctx, d); p.Conflicts != 1 {
		t.Fatalf("both changed: %+v", p)
	}
	if read(t, save) != "local" {
		t.Fatal("Check changed a local file")
	}
}

func fakePort(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	write(t, p, "#!/bin/sh\n")
	os.Chmod(p, 0o755)
	return p
}

func TestQuakeSavesPerPort(t *testing.T) {
	srv := newFake()
	d, root := setup(t, "steamdeck")
	d.API = srv
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	base := filepath.Join(root, "quake")
	d.State.Quake = map[string]state.QuakePackage{
		"q1": {Title: "AD", BaseDir: base, Gamedir: "ad", Files: []string{"pak0.pak"}},
		"q2": {Title: "Copper", BaseDir: base, Gamedir: "copper", Files: []string{"pak0.pak"}},
	}
	d.Cfg.Quake.Ports = []quake.Port{
		{Name: "Quakespasm", Path: fakePort(t, root, "quakespasm")},
		{Name: "Ironwail", Path: fakePort(t, root, "ironwail")},
	}
	d.Cfg.Quake.Port = "Ironwail"
	// ad: Ironwail keeps its saves in its user folder; Quakespasm's are in the gamedir.
	write(t, filepath.Join(home, ".ironwail", "ad", "s0.sav"), "ironwail save")
	write(t, filepath.Join(home, ".ironwail", "ad", "config.cfg"), "ironwail cfg")
	write(t, filepath.Join(base, "ad", "s1.sav"), "quakespasm save")
	write(t, filepath.Join(base, "ad", "pak0.pak"), "not a save")
	write(t, filepath.Join(base, "ad", "autoexec.cfg"), "not synced")
	write(t, filepath.Join(base, "ad", "maps", "deep.sav"), "only top level")
	// copper: no Ironwail user folder, so Ironwail uses the gamedir and Quakespasm shares it.
	write(t, filepath.Join(base, "copper", "s0.sav"), "copper save")

	res, err := Sync(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"steamdeck|package/q1|ironwail/config.cfg", "steamdeck|package/q1|ironwail/s0.sav",
		"steamdeck|package/q1|quakespasm/s1.sav", "steamdeck|package/q2|ironwail/s0.sav",
	}
	var got []string
	for k := range srv.files {
		if strings.Contains(k, "package/q") {
			got = append(got, k)
		}
	}
	sort.Strings(got)
	if strings.Join(got, "\n") != strings.Join(want, "\n") || res.Uploaded != len(got) {
		t.Fatalf("uploaded %d:\n%s", res.Uploaded, strings.Join(got, "\n"))
	}

	// A save from the server lands in the mapped folder; other files under the scope do not.
	srv.files["steamdeck|package/q1|quakespasm/s2.sav"] = &fakeFile{[]byte("other device"), 1}
	srv.files["steamdeck|package/q1|quakespasm/progs.dat"] = &fakeFile{[]byte("evil"), 1}
	if _, err := Sync(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(base, "ad", "s2.sav")) != "other device" {
		t.Fatal("save not downloaded")
	}
	if _, err := os.Stat(filepath.Join(base, "ad", "progs.dat")); err == nil {
		t.Fatal("non-save file written into the gamedir")
	}

	// Limited to Doom, Quake files are left alone; limited to Quake, Doom's are.
	write(t, filepath.Join(base, "copper", "s9.sav"), "new")
	write(t, filepath.Join(root, "saves", "pkg_1", "UZDoom", "save01.zds"), "doom")
	d.Game = config.GameDoom
	if res, _ := Sync(context.Background(), d); res.Uploaded != 1 {
		t.Fatalf("doom only: %+v", res)
	}
	d.Game = config.GameQuake
	if res, _ := Sync(context.Background(), d); res.Uploaded != 1 || srv.files["steamdeck|package/q2|ironwail/s9.sav"] == nil {
		t.Fatalf("quake only: %+v", res)
	}
}

func TestQuakeSavesWithoutPorts(t *testing.T) {
	srv := newFake()
	d, root := setup(t, "x")
	d.API = srv
	t.Setenv("HOME", filepath.Join(root, "home"))
	base := filepath.Join(root, "quake")
	d.State.Quake = map[string]state.QuakePackage{"q1": {BaseDir: base, Gamedir: "ad"}}
	write(t, filepath.Join(base, "ad", "s0.sav"), "s")
	if _, err := Sync(context.Background(), d); err != nil || srv.files["x|package/q1|quake/s0.sav"] == nil {
		t.Fatalf("%v %v", err, srv.files)
	}
}

// In the shared space two devices see each other's saves without a pull, and switching from the
// per-device space keeps every local file (equal ones are adopted, different ones conflict).
func TestSharedSpaceAcrossDevices(t *testing.T) {
	srv := newFake()
	legion, rootA := setup(t, "legion")
	legion.API = srv
	saveA := filepath.Join(rootA, "saves", "pkg_1", "UZDoom", "save01.zds")
	write(t, saveA, "v1")
	// The Legion synced to its own space before the shared space existed.
	if _, err := Sync(context.Background(), legion); err != nil {
		t.Fatal(err)
	}
	legion.Cfg.SaveSpace = "" // now shared (the default)
	if res, err := Sync(context.Background(), legion); err != nil || res.Uploaded != 1 {
		t.Fatalf("legion shared sync = %+v %v", res, err)
	}
	if _, ok := srv.files["shared|package/pkg_1|uzdoom/save01.zds"]; !ok {
		t.Fatalf("not uploaded to the shared space: %v", srv.files)
	}

	zenbook, rootB := setup(t, "zenbook")
	zenbook.API = srv
	zenbook.Cfg.SaveSpace = "shared"
	if res, err := Sync(context.Background(), zenbook); err != nil || res.Downloaded != 1 {
		t.Fatalf("zenbook first sync = %+v %v", res, err)
	}
	saveB := filepath.Join(rootB, "saves", "pkg_1", "UZDoom", "save01.zds")
	if read(t, saveB) != "v1" {
		t.Fatal("zenbook did not get the save")
	}
	write(t, saveB, "v2")
	if res, err := Sync(context.Background(), zenbook); err != nil || res.Uploaded != 1 {
		t.Fatalf("zenbook upload = %+v %v", res, err)
	}
	if res, err := Sync(context.Background(), legion); err != nil || res.Downloaded != 1 || read(t, saveA) != "v2" {
		t.Fatalf("legion pick-up = %+v %v %q", res, err, read(t, saveA))
	}
	if legion.State.SavesSpace != "shared" {
		t.Fatalf("SavesSpace = %q", legion.State.SavesSpace)
	}
}

func TestQuake2AndHalfLifeSaveTargets(t *testing.T) {
	home := t.TempDir()
	q2, hl := filepath.Join(home, "q2"), filepath.Join(home, "hl")
	os.MkdirAll(filepath.Join(q2, "zaero"), 0o755)
	os.MkdirAll(filepath.Join(home, ".yq2", "zaero", "save"), 0o755)
	os.MkdirAll(filepath.Join(hl, "they", "SAVE"), 0o755)
	st := &state.State{Quake: map[string]state.QuakePackage{
		"zaero": {Game: "quake2", BaseDir: q2, Gamedir: "zaero"},
		"they":  {Game: "halflife", BaseDir: hl, Gamedir: "they"},
	}}
	cfg := &config.Config{}
	q := gameDirSaveTargets(cfg, st, config.GameQuake2, home)
	if len(q) != 1 || q[0].root != filepath.Join(home, ".yq2", "zaero", "save") || q[0].prefix != "quake2/" || q[0].scope != "package/zaero" {
		t.Fatalf("quake2 targets = %+v", q)
	}
	h := gameDirSaveTargets(cfg, st, config.GameHalfLife, home)
	if len(h) != 1 || h[0].root != filepath.Join(hl, "they", "SAVE") {
		t.Fatalf("halflife targets = %+v", h)
	}
	if len(quakeTargets(cfg, st, home)) != 0 {
		t.Fatal("Quake II and Half-Life packages mapped as Quake")
	}
}

func TestBuildSaveTargets(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".config/eduke32"), 0o755)
	cfg := &config.Config{}
	cfg.Settings(config.GameBuild).Ports = []quake.Port{{Name: "EDuke32", Path: "/usr/bin/eduke32"}, {Name: "Raze", Flatpak: "org.zdoom.Raze"}}
	cfg.LibraryDir = filepath.Join(home, "lib")
	st := &state.State{Build: map[string]state.BuildPackage{"pkg_op": {Title: "Op"}}}
	ts := buildSaveTargets(cfg, st, home)
	if len(ts) != 4 || ts[0].scope != "engine/eduke32" || ts[0].root != filepath.Join(home, ".config/eduke32") ||
		ts[0].exts[0] != ".esv" || ts[2].scope != "engine/raze" || ts[2].exts != nil {
		t.Fatalf("targets = %+v", ts)
	}
	// Each package's saves live in its own folder, per port, in the package's scope.
	if ts[1].scope != "package/pkg_op" || ts[1].root != cfg.SaveDir("pkg_op", "EDuke32") || ts[1].prefix != "eduke32/" ||
		ts[3].scope != "package/pkg_op" || ts[3].prefix != "raze/" {
		t.Fatalf("package targets = %+v %+v", ts[1], ts[3])
	}
	// During a swap the port folder holds the package's saves: no engine target then.
	os.WriteFile(filepath.Join(home, ".config/eduke32", ".fps-bridge-saves.json"), []byte(`{}`), 0o644)
	ts = buildSaveTargets(cfg, st, home)
	if len(ts) != 3 || ts[0].scope != "package/pkg_op" {
		t.Fatalf("targets during a swap = %+v", ts)
	}
}

// Saves of the base games played without a mod sync under engine/<game>-<folder>: Quake's *.sav
// only (never config.cfg or game data), Quake II's and Half-Life's save folders. Folders that are
// not installed are not mapped, and nothing but save files is written into a base game folder.
func TestBaseGameSaves(t *testing.T) {
	srv := newFake()
	d, root := setup(t, "legion")
	d.API = srv
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	q1, q2, hl := filepath.Join(root, "quake"), filepath.Join(root, "q2"), filepath.Join(root, "hl")
	d.Cfg.Quake.BaseDir = q1
	d.Cfg.Settings(config.GameQuake2).BaseDir = q2
	d.Cfg.Settings(config.GameHalfLife).BaseDir = hl
	d.Cfg.Quake.Ports = []quake.Port{{Name: "Quakespasm", Path: fakePort(t, root, "quakespasm")}}

	write(t, filepath.Join(q1, "id1", "pak0.pak"), "game data")
	write(t, filepath.Join(q1, "id1", "config.cfg"), "bindings")
	write(t, filepath.Join(q1, "id1", "s0.sav"), "e1m1")
	write(t, filepath.Join(q1, "hipnotic", "s1.sav"), "hip")
	write(t, filepath.Join(home, ".yq2", "baseq2", "save", "save1", "game.ssv"), "q2 save")
	write(t, filepath.Join(q2, "baseq2", "pak0.pak"), "q2 data")
	write(t, filepath.Join(hl, "valve", "SAVE", "quick.sav"), "hl save")
	write(t, filepath.Join(hl, "valve", "halflife.wad"), "hl data")

	if _, err := Sync(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	var got []string
	for k := range srv.files {
		got = append(got, k)
	}
	sort.Strings(got)
	want := []string{
		"legion|engine/halflife-valve|halflife/quick.sav",
		"legion|engine/quake-hipnotic|quakespasm/s1.sav",
		"legion|engine/quake-id1|quakespasm/s0.sav",
		"legion|engine/quake2-baseq2|quake2/save1/game.ssv",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("uploaded:\n%s", strings.Join(got, "\n"))
	}

	// From another device: a new save lands; a newer copy of a save replaces this one (unchanged
	// here since the last sync); anything that is not a save is refused; a folder that is not
	// installed here (rogue) is not created.
	srv.files["legion|engine/quake-id1|quakespasm/s2.sav"] = &fakeFile{[]byte("e1m2"), 1}
	srv.files["legion|engine/quake-id1|quakespasm/s0.sav"].data = []byte("e1m1 later")
	srv.files["legion|engine/quake-id1|quakespasm/s0.sav"].version++
	srv.files["legion|engine/quake-id1|quakespasm/pak0.pak"] = &fakeFile{[]byte("evil"), 1}
	srv.files["legion|engine/quake-id1|quakespasm/config.cfg"] = &fakeFile{[]byte("evil"), 1}
	srv.files["legion|engine/quake-rogue|quakespasm/s0.sav"] = &fakeFile{[]byte("rogue"), 1}
	if _, err := Sync(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(q1, "id1", "s2.sav")) != "e1m2" || read(t, filepath.Join(q1, "id1", "s0.sav")) != "e1m1 later" {
		t.Fatal("saves not brought down")
	}
	if read(t, filepath.Join(q1, "id1", "pak0.pak")) != "game data" || read(t, filepath.Join(q1, "id1", "config.cfg")) != "bindings" {
		t.Fatal("a non-save file in id1 was changed")
	}
	if _, err := os.Stat(filepath.Join(q1, "rogue")); err == nil {
		t.Fatal("a base game folder was created")
	}

	// Limited to Quake II, only its base saves are looked at.
	if ts := targets(d.Cfg, d.State, config.GameQuake2); len(ts) != 1 || ts[0].scope != "engine/quake2-baseq2" {
		t.Fatalf("quake2 targets = %+v", ts)
	}
}

// vkQuake2 cannot read the other Quake II ports' saves (nor they its): they never share a folder
// in the scope, whichever ports a device has.
func TestVkQuake2SavesAreApart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", "")
	gd := filepath.Join(home, "q2", "zer0")
	os.MkdirAll(filepath.Join(gd, "save"), 0o755)
	exe := func(name, body string) quake.Port {
		p := filepath.Join(home, name)
		os.WriteFile(p, []byte(body), 0o755)
		return quake.Port{Name: name, Path: p}
	}
	vk, arch, yq := exe("vkquake2", "original"), exe("vkquake2-arch", "/vkQuake2/%s/save/"), exe("yquake2", "yamagi")
	yqDir := filepath.Join(home, ".yq2", "zer0", "save")
	for _, c := range []struct {
		name  string
		ports []quake.Port
		want  []saveFolder
	}{
		{"original", []quake.Port{vk}, []saveFolder{{filepath.Join(gd, "save"), "vkquake2/"}}},
		{"Arch", []quake.Port{arch}, []saveFolder{{filepath.Join(home, ".local/share/vkQuake2/zer0/save"), "vkquake2/"}}},
		{"with Yamagi", []quake.Port{yq, vk}, []saveFolder{{filepath.Join(gd, "save"), "vkquake2/"}, {yqDir, "quake2/"}}},
		{"Yamagi", []quake.Port{yq}, []saveFolder{{filepath.Join(gd, "save"), "quake2/"}}},
	} {
		cfg := &config.Config{}
		cfg.Settings(config.GameQuake2).Ports = c.ports
		got := gameDirSaveFolders(cfg, config.GameQuake2, home, gd, "zer0")
		if len(got) != len(c.want) || got[0] != c.want[0] || got[len(got)-1] != c.want[len(c.want)-1] {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// Yamagi uses ~/.yq2 when it exists, else its XDG folder; the bridge must not create the first
// beside the second.
func TestYamagiSaveFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_DATA_HOME", "")
	gd := filepath.Join(home, "q2", "supstat")
	root := func() string { return gameDirSaveFolder(config.GameQuake2, home, gd, "supstat") }
	old, xdg := filepath.Join(home, ".yq2"), filepath.Join(home, ".local/share/YamagiQ2")
	if got := root(); got != filepath.Join(old, "supstat", "save") {
		t.Fatalf("nothing there yet: %s", got)
	}
	os.MkdirAll(filepath.Join(xdg, "baseq2"), 0o755)
	if got := root(); got != filepath.Join(xdg, "supstat", "save") {
		t.Fatalf("XDG: %s", got)
	}
	os.MkdirAll(old, 0o755)
	if got := root(); got != filepath.Join(old, "supstat", "save") {
		t.Fatalf("~/.yq2 wins when it exists: %s", got)
	}
}

func TestSaveSyncSaysWhatItFound(t *testing.T) {
	srv := newFake()
	d, root := setup(t, "legion")
	d.API = srv
	home := filepath.Join(root, "home")
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	q2 := filepath.Join(root, "q2")
	d.Cfg.Settings(config.GameQuake2).BaseDir = q2
	d.State.Quake = map[string]state.QuakePackage{"pkg_n": {Game: "quake2", Title: "NailBomb", BaseDir: q2, Gamedir: "nailbomb"}}
	write(t, filepath.Join(q2, "nailbomb", "pak0.pak"), "x")
	write(t, filepath.Join(q2, "baseq2", "pak0.pak"), "x")
	yq2 := filepath.Join(home, ".local/share/YamagiQ2")
	write(t, filepath.Join(yq2, "nailbomb", "save", "save0", "game.ssv"), "a")
	write(t, filepath.Join(yq2, "nailbomb", "save", "save0", "server.ssv"), "b")
	write(t, filepath.Join(yq2, "baseq2", "save", "save0", "game.ssv"), "c")
	var logs []string
	d.Log = func(m string) { logs = append(logs, m) }
	for i, up := range []int{3, 0} {
		logs = nil
		res, err := Sync(context.Background(), d)
		if err != nil || res.Uploaded != up || res.Local != 3 {
			t.Fatalf("sync %d: %+v %v", i, res, err)
		}
		if !strings.Contains(strings.Join(logs, "\n"), "NailBomb 2, Quake II (baseq2) 1") {
			t.Fatalf("log = %q", logs)
		}
	}
}

// The settings for every mod travel between devices like a save, per port.
func TestPortSettingsSync(t *testing.T) {
	srv := newFake()
	d, root := setup(t, "legion")
	d.API = srv
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "a"))
	d.Cfg.Settings(config.GameQuake2).Ports = []quake.Port{{Name: "Yamagi Quake II", Path: fakePort(t, root, "yquake2")}}
	write(t, filepath.Join(PortSettingsDir("yamagi-quake-ii"), "defaults.cfg"), "set sensitivity \"7\"\n")
	if _, err := Sync(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if f := srv.files["legion|engine/yamagi-quake-ii|defaults.cfg"]; f == nil {
		t.Fatalf("not uploaded: %v", srv.files)
	}
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "b")) // another device
	d.State.Saves = nil
	if _, err := Sync(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(PortSettingsDir("yamagi-quake-ii"), "defaults.cfg")); !strings.Contains(got, "sensitivity") {
		t.Fatalf("not brought here: %q", got)
	}
}
