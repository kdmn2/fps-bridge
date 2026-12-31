// Package savesync keeps saved games and source-port config files in step with the server's
// per-device saves store (the server's docs/SAVES_API.md). Nothing is ever deleted and
// nothing is overwritten when both sides changed: the server's copy is saved next to the
// local file as a conflict copy instead.
package savesync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/build"
	"fps-bridge/internal/config"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/runner"
	"fps-bridge/internal/state"
)

const (
	maxFileBytes = 8 << 20
	maxSegments  = 4
)

// API is the part of the saves client the sync needs; tests replace it.
type API interface {
	List(ctx context.Context, device string) ([]bmm.SaveItem, error)
	Get(ctx context.Context, device, scope, path string) ([]byte, error)
	Put(ctx context.Context, device, scope, path string, data []byte, modified time.Time, ifVersion int64) (int64, error)
}

type Deps struct {
	// Game limits the sync to one game's files (config.GameDoom, config.GameQuake, ...), or "" for
	// every game.
	Game  string
	Cfg   *config.Config
	API   API
	State *state.State
	Log   func(string)
}

type Result struct {
	Uploaded, Downloaded, Conflicts, Unchanged int
	Local                                      int // save files found on this device
	Settings                                   int // settings files found on this device
	Warnings                                   []string
}

// pass is one of the two halves of a sync: the saves, in the space all devices share (or this
// device's own, config.SaveSpaceID), and the settings files, always in this device's own space.
type pass struct {
	configs bool
	space   string // saves API device id
	bases   map[string]state.SaveBase
	ts      []target
	// first: this device synced its settings with the saves until now (bridges up to v0.22). What
	// it has is what it plays with, so that goes to its own space without a question.
	first bool
}

// movesConfigs reports whether this device has synced before, but never its settings on their own.
func (d Deps) movesConfigs() bool {
	return d.State.ConfigsSpace == "" && (d.State.SavesSpace != "" || len(d.State.Saves) > 0)
}

// passes are the halves of a sync, without changing the state. Bases recorded against another
// space (switching between the shared and the per-device space, a renamed device) say nothing about
// this one and are left out, so every file is compared afresh: equal files are adopted, different
// ones become conflicts, nothing is overwritten.
func (d Deps) passes() (saves, configs pass) {
	saves = pass{space: d.Cfg.SaveSpaceID(), bases: d.State.Saves, ts: targets(d.Cfg, d.State, d.Game)}
	owner := d.State.SavesSpace
	if owner == "" {
		owner = d.Cfg.DeviceID
	}
	if owner != saves.space || saves.bases == nil {
		saves.bases = map[string]state.SaveBase{}
	}
	configs = pass{configs: true, space: d.Cfg.DeviceID, bases: d.State.Configs, first: d.movesConfigs()}
	game := d.Game
	if configs.first {
		game = "" // once, for every game
	}
	configs.ts = configTargets(d.Cfg, d.State, game, fsutil.Home())
	if configs.bases == nil || !configs.first && d.State.ConfigsSpace != configs.space {
		configs.bases = map[string]state.SaveBase{}
	}
	return saves, configs
}

// adopt is passes with their bases put into the state, for what changes them.
func (d Deps) adopt() (saves, configs pass) {
	saves, configs = d.passes()
	d.State.Saves, d.State.SavesSpace = saves.bases, saves.space
	d.State.Configs = configs.bases
	if !configs.first {
		d.State.ConfigsSpace = configs.space
	}
	return saves, configs
}

func (d Deps) logf(format string, a ...any) {
	if d.Log != nil {
		d.Log(fmt.Sprintf(format, a...))
	}
}

// target is one local folder mapped onto a server scope.
type target struct {
	scope  string
	root   string
	prefix string   // added in front of the file's path inside root
	exts   []string // when set: only top-level files with these endings
	// ask: a base game's own folder. Its settings are backed up, but written there only when the
	// player says so (Settle, Pull).
	ask bool
}

// targets maps the saves of the configured source ports and synced packages onto local folders;
// configTargets does it for their settings.
func targets(cfg *config.Config, st *state.State, game string) []target {
	var out []target
	seen := map[string]bool{}
	add := func(t target) {
		key := t.scope + "|" + t.root + "|" + t.prefix
		if t.root == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, t)
	}
	var pkgIDs []string
	for id := range st.Packages {
		pkgIDs = append(pkgIDs, id)
	}
	sort.Strings(pkgIDs)
	for _, p := range cfg.Ports {
		key := config.Slug(p.Name)
		if key == "" {
			continue
		}
		if p.ConfigDir != "" {
			if cfg.SharedSaves {
				if runner.IsHelion(p.Name) { // beside its settings
					add(target{scope: "engine/" + key, root: runner.SettingsDir(expand(p.ConfigDir)), prefix: "savegames/", exts: []string{".hsg"}})
					continue
				}
				add(target{scope: "engine/" + key, root: filepath.Join(expand(p.ConfigDir), "savegames"), prefix: "savegames/"})
			}
		}
		if cfg.SharedSaves {
			continue
		}
		for _, id := range pkgIDs {
			add(target{scope: "package/" + id, root: cfg.SaveDir(id, p.Name), prefix: key + "/"})
		}
		for slug := range st.DoomGames {
			if scope := config.GameDoom + "-" + slug; len(scope) <= 40 { // what the server takes
				add(target{scope: "engine/" + scope, root: cfg.SaveDir("game_"+slug, p.Name), prefix: key + "/"})
			}
		}
	}
	if game != "" && game != config.GameDoom {
		out = nil
	}
	if game == "" || game == config.GameQuake {
		for _, t := range quakeTargets(cfg, st, fsutil.Home()) {
			add(t)
		}
	}
	for _, g := range []string{config.GameQuake2, config.GameHalfLife} {
		if game == "" || game == g {
			for _, t := range gameDirSaveTargets(cfg, st, g, fsutil.Home()) {
				add(t)
			}
		}
	}
	for _, g := range []string{config.GameQuake, config.GameQuake2, config.GameHalfLife} {
		if game == "" || game == g {
			for _, t := range baseGameSaveTargets(cfg, g, fsutil.Home()) {
				add(t)
			}
		}
	}
	if game == "" || game == config.GameBuild {
		for _, t := range buildSaveTargets(cfg, st, fsutil.Home()) {
			add(t)
		}
	}
	return out
}

// buildSaveTargets maps the save folders of the configured Build ports (docs/GAMES.md). The
// ports keep one save folder for every mod, so the bridge swaps a package's saves in while it
// plays (build.BeginSaveSwap) and keeps them in that package's own folder (cfg.SaveDir) the rest
// of the time, synced to the package's scope under "<port>/" like Doom's. What the port folder
// holds outside a swap (the base game played on its own) goes to the port's engine scope, under
// "saves/".
func buildSaveTargets(cfg *config.Config, st *state.State, home string) []target {
	var ids []string
	for id := range st.Build {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []target
	seen := map[string]bool{}
	for _, p := range cfg.For(config.GameBuild).Ports {
		key := config.Slug(p.Name)
		root, exts, ok := build.SaveLocation(key, home)
		if !ok || seen[key] {
			continue
		}
		seen[key] = true
		// While a package's saves are swapped in (its game is running, or it crashed before the
		// swap was undone) the port folder holds that package's saves: leave it alone.
		if !build.SwapActive(root) {
			out = append(out, target{scope: "engine/" + key, root: root, prefix: "saves/", exts: exts})
		}
		for _, id := range ids {
			out = append(out, target{scope: "package/" + id, root: cfg.SaveDir(id, p.Name), prefix: key + "/"})
		}
	}
	return out
}

// gameDirSaveTargets maps the save folders of each installed Quake II or Half-Life package onto
// its package scope (docs/GAMES.md): Quake II keeps saves in <user folder>/<gamedir>/save
// (Yamagi ~/.yq2 or $XDG_DATA_HOME/YamagiQ2, Q2PRO ~/.q2pro) or <gamedir>/save, Half-Life in <gamedir>/SAVE. The whole save
// tree is synced; the first folder that exists wins, so each package maps one folder. vkQuake2's
// saves are kept apart (see gameDirSaveFolders).
func gameDirSaveTargets(cfg *config.Config, st *state.State, game, home string) []target {
	var ids []string
	for id, p := range st.Quake {
		if p.GameOf() == game && p.AddonOf == "" { // add-ons: saves sync with their mod's
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	var out []target
	for _, id := range ids {
		p := st.Quake[id]
		if p.BaseDir == "" || p.Gamedir == "" {
			continue
		}
		gd := filepath.Join(p.BaseDir, p.Gamedir)
		if !fsutil.Exists(gd) {
			continue
		}
		for _, f := range gameDirSaveFolders(cfg, game, home, gd, p.Gamedir) {
			out = append(out, target{scope: "package/" + id, root: f.root, prefix: f.prefix})
		}
	}
	return out
}

// YamagiHome is Yamagi Quake II's folder for settings and saves, chosen as it does itself: ~/.yq2
// when that exists, else (8.70 and later builds with XDG support) $XDG_DATA_HOME/YamagiQ2. Making
// ~/.yq2 beside the second would move the player to an empty folder.
func YamagiHome(home string) string {
	old := filepath.Join(home, ".yq2")
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	if xdg := filepath.Join(data, "YamagiQ2"); !fsutil.Exists(old) && fsutil.Exists(xdg) {
		return xdg
	}
	return old
}

type saveFolder struct{ root, prefix string }

// gameDirSaveFolders are the save folders of the game folder gd (named gamedir) with their prefix
// in the scope. The Quake II ports share "quake2/", except vkQuake2: the ports cannot read each
// other's saves but name them alike (save0, ...), so sharing would overwrite one with the other.
// Its saves go under "vkquake2/", and with only that port here nothing else is mapped.
func gameDirSaveFolders(cfg *config.Config, game, home, gd, gamedir string) []saveFolder {
	var out []saveFolder
	others := true
	taken := ""
	if game == config.GameQuake2 {
		ports := cfg.For(game).Ports
		for i := range ports {
			if ports[i].IsVkQuake2() && ports[i].Problem() == "" {
				taken = quake.VkQuake2SaveDir(ports[i], home, gd, gamedir)
				out = append(out, saveFolder{taken, "vkquake2/"})
				others = false
				break
			}
		}
		for i := range ports {
			others = others || !ports[i].IsVkQuake2() && ports[i].Problem() == ""
		}
	}
	if others {
		if root := gameDirSaveFolder(game, home, gd, gamedir); root != "" && root != taken {
			out = append(out, saveFolder{root, game + "/"})
		} else if root != "" {
			out = append(out, saveFolder{filepath.Join(YamagiHome(home), gamedir, "save"), game + "/"})
		}
	}
	return out
}

// gameDirSaveFolder is where Quake II or Half-Life keeps the saves of the game folder gd (named
// gamedir): the first candidate that exists, else the port's usual one.
func gameDirSaveFolder(game, home, gd, gamedir string) string {
	var cands []string
	switch game {
	case config.GameQuake2:
		cands = []string{
			filepath.Join(YamagiHome(home), gamedir, "save"),
			filepath.Join(home, ".var/app/org.yamagi.YamagiQ2/.yq2", gamedir, "save"),
			filepath.Join(home, ".var/app/org.yamagi.YamagiQ2/data/YamagiQ2", gamedir, "save"),
			filepath.Join(home, ".q2pro", gamedir, "save"),
			filepath.Join(gd, "save"),
		}
	case config.GameHalfLife:
		cands = []string{filepath.Join(gd, "SAVE"), filepath.Join(gd, "save")}
	default:
		return ""
	}
	root := cands[len(cands)-1]
	if game == config.GameQuake2 {
		root = cands[0] // Yamagi, the preferred port
	}
	for _, c := range cands {
		if fsutil.Exists(c) {
			return c
		}
	}
	return root
}

// baseGameSaveTargets maps the saves of the base game and its official add-ons played without a
// mod (Quake: id1, hipnotic, rogue; Quake II: baseq2, xatrix, rogue; Half-Life: valve, gearbox,
// bshift) onto the scope engine/<game>-<folder>, under "<port>/" for Quake like a package's and
// "<game>/" for the others. Only folders already on this device are mapped, and only save files:
// Quake's top-level *.sav and Quake II's or Half-Life's save folder. Nothing
// else in a base game folder is read or written.
func baseGameSaveTargets(cfg *config.Config, game, home string) []target {
	spec := quake.SpecFor(game)
	base := expand(cfg.For(game).BaseDir)
	if spec == nil || base == "" {
		return nil
	}
	folders := spec.Reserved()
	sort.Strings(folders)
	var ports []quake.Port
	if game == config.GameQuake {
		seen := map[string]bool{}
		addPort := func(p *quake.Port) {
			if p == nil || p.Problem() != "" {
				return
			}
			if k := config.Slug(p.Name); k != "" && !seen[k] {
				seen[k] = true
				ports = append(ports, *p)
			}
		}
		addPort(cfg.QuakePort())
		for i := range cfg.Quake.Ports {
			addPort(&cfg.Quake.Ports[i])
		}
	}
	var out []target
	for _, folder := range folders {
		gd := filepath.Join(base, folder)
		if !fsutil.Exists(gd) {
			continue // that game or add-on is not installed here
		}
		scope := "engine/" + game + "-" + strings.ToLower(folder)
		if game != config.GameQuake {
			for _, f := range gameDirSaveFolders(cfg, game, home, gd, folder) {
				out = append(out, target{scope: scope, root: f.root, prefix: f.prefix})
			}
			continue
		}
		if len(ports) == 0 {
			out = append(out, target{scope: scope, root: gd, prefix: "quake/", exts: quakeSaveExts})
			continue
		}
		claimed := map[string]bool{}
		for _, port := range ports {
			root := filepath.Clean(quakeFolder(port, home, gd, folder))
			if claimed[root] {
				continue
			}
			claimed[root] = true
			out = append(out, target{scope: scope, root: root, prefix: config.Slug(port.Name) + "/", exts: quakeSaveExts})
		}
	}
	return out
}

var (
	configExts    = []string{".ini", ".cfg"}
	quakeSaveExts = []string{".sav"}
)

// hasExt reports whether name ends in one of exts; an entry without a leading dot is a whole
// file name instead.
func hasExt(name string, exts []string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	for _, e := range exts {
		if ext == e || !strings.HasPrefix(e, ".") && strings.EqualFold(filepath.Base(name), e) {
			return true
		}
	}
	return false
}

// holdsSaves reports whether dir has a *.sav file at its top level.
func holdsSaves(dir string) bool {
	m, _ := filepath.Glob(filepath.Join(dir, "*.sav"))
	return len(m) > 0
}

// quakeFolder is where port keeps a gamedir's saves. Ironwail may use its user folder
// (~/.ironwail/<gamedir>, or the Flatpak's copy) instead of the gamedir. The program itself tells
// which (quake.Port.IronwailUserDir); when it cannot be read, the first of those
// folders that holds saves wins, else an existing user folder, else the gamedir. Other ports
// write into the gamedir.
func quakeFolder(p quake.Port, home, gamedirPath, gamedir string) string {
	if !p.IsIronwail() {
		return gamedirPath
	}
	if userDir, known := p.IronwailUserDir(); known {
		if userDir {
			return quake.IronwailUserDirs(home, gamedir)[0]
		}
		return gamedirPath
	}
	cands := append(quake.IronwailUserDirs(home, gamedir), gamedirPath)
	for _, c := range cands {
		if holdsSaves(c) {
			return c
		}
	}
	for _, c := range cands[:len(cands)-1] {
		if fsutil.Exists(c) {
			return c
		}
	}
	return gamedirPath
}

// quakeTargets maps each installed Quake package's saves (*.sav, top level only)
// onto its package scope, one folder per configured Quake port under "<port>/", like Doom's
// per-package, per-port folders. The chosen port comes first; a folder already mapped for one
// port is not mapped again for another. Without any port the gamedir is mapped as "quake/".
func quakeTargets(cfg *config.Config, st *state.State, home string) []target {
	var ports []quake.Port
	seenKey := map[string]bool{}
	addPort := func(p *quake.Port) {
		if p == nil || p.Problem() != "" {
			return
		}
		if k := config.Slug(p.Name); k != "" && !seenKey[k] {
			seenKey[k] = true
			ports = append(ports, *p)
		}
	}
	addPort(cfg.QuakePort())
	for i := range cfg.Quake.Ports {
		addPort(&cfg.Quake.Ports[i])
	}
	var ids []string
	for id, p := range st.Quake {
		// An add-on shares its mod's folder, and so its saves: they sync with the mod's.
		if p.GameOf() == config.GameQuake && p.AddonOf == "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	var out []target
	for _, id := range ids {
		p := st.Quake[id]
		if p.BaseDir == "" || p.Gamedir == "" {
			continue
		}
		gd := filepath.Join(p.BaseDir, p.Gamedir)
		if !fsutil.Exists(gd) {
			continue // not installed here
		}
		if len(ports) == 0 {
			out = append(out, target{scope: "package/" + id, root: gd, prefix: "quake/", exts: quakeSaveExts})
			continue
		}
		claimed := map[string]bool{}
		for _, port := range ports {
			root := filepath.Clean(quakeFolder(port, home, gd, p.Gamedir))
			if claimed[root] {
				continue
			}
			claimed[root] = true
			out = append(out, target{scope: "package/" + id, root: root, prefix: config.Slug(port.Name) + "/", exts: quakeSaveExts})
		}
	}
	return out
}

func expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		return filepath.Join(fsutil.Home(), strings.TrimPrefix(p, "~"))
	}
	return p
}

type localFile struct {
	scope, path, abs string
	sha              string
	size             int64
	mod              time.Time
	ask              bool // target.ask
}

// foundSummary lists whose save files were found, with their number ("NailBomb 22, Zer0 Signal 4"),
// so a sync with nothing new still shows that it saw them.
func foundSummary(st *state.State, local map[string]localFile) string {
	count := map[string]int{}
	for _, f := range local {
		count[scopeTitle(st, f.scope)]++
	}
	names := make([]string, 0, len(count))
	for n := range count {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	for i, n := range names {
		names[i] = fmt.Sprintf("%s %d", n, count[n])
	}
	return strings.Join(names, ", ")
}

// scopeTitle names a scope for people: a package's title, "Quake II (baseq2)", or the port's key.
func scopeTitle(st *state.State, scope string) string {
	kind, id, _ := strings.Cut(scope, "/")
	if kind == "package" {
		if p, ok := st.Quake[id]; ok && p.Title != "" {
			return p.Title
		}
		if p, ok := st.Build[id]; ok && p.Title != "" {
			return p.Title
		}
		if t, _ := st.Packages[id].Preset["name"].(string); t != "" {
			return t
		}
		return id
	}
	if slug, ok := strings.CutPrefix(id, config.GameDoom+"-"); ok && st.DoomGames[slug].Title != "" {
		return st.DoomGames[slug].Title
	}
	for _, g := range []string{config.GameQuake2, config.GameQuake, config.GameHalfLife} {
		if folder, ok := strings.CutPrefix(id, g+"-"); ok {
			return config.GameTitle(g) + " (" + folder + ")"
		}
	}
	return id
}

func skipName(name string) bool {
	return strings.HasPrefix(name, ".") || strings.Contains(name, ".tmp") ||
		strings.Contains(name, ".conflict-") || strings.Contains(name, ".before-pull-")
}

func validRemotePath(p string) bool {
	if p == "" || len(p) > 200 || strings.HasPrefix(p, "/") || strings.Contains(p, `\`) {
		return false
	}
	segs := strings.Split(p, "/")
	if len(segs) > maxSegments {
		return false
	}
	for _, s := range segs {
		if s == "" || s == "." || s == ".." {
			return false
		}
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// scan lists the local files of one target.
func scan(t target) []localFile {
	var out []localFile
	filepath.WalkDir(t.root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(t.root, path)
		if rerr != nil || rel == "." {
			return nil
		}
		if e.IsDir() {
			if skipName(e.Name()) || t.exts != nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !e.Type().IsRegular() || skipName(e.Name()) {
			return nil
		}
		if t.exts != nil && !hasExt(e.Name(), t.exts) {
			return nil
		}
		info, err := e.Info()
		if err != nil || info.Size() > maxFileBytes {
			return nil
		}
		remote := t.prefix + filepath.ToSlash(rel)
		if !validRemotePath(remote) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		out = append(out, localFile{scope: t.scope, path: remote, abs: path, sha: hashBytes(data), size: int64(len(data)), mod: info.ModTime(), ask: t.ask})
		return nil
	})
	return out
}

// resolve maps a remote (scope, path) to a local file, or "" if no folder is mapped to it.
func resolve(ts []target, scope, path string) string {
	abs, _ := locate(ts, scope, path)
	return abs
}

// locate is resolve, with whether that folder is written to only when the player says so.
func locate(ts []target, scope, path string) (abs string, ask bool) {
	if !validRemotePath(path) {
		return "", false
	}
	for _, t := range ts {
		if t.scope != scope || (t.prefix != "" && !strings.HasPrefix(path, t.prefix)) {
			continue
		}
		rest := strings.TrimPrefix(path, t.prefix)
		if t.exts != nil && (strings.Contains(rest, "/") || !hasExt(rest, t.exts)) {
			continue
		}
		abs := filepath.Join(t.root, filepath.FromSlash(rest))
		if r, err := filepath.Rel(t.root, abs); err != nil || strings.HasPrefix(r, "..") {
			continue
		}
		return abs, t.ask
	}
	return "", false
}

func baseKey(scope, path string) string { return scope + "|" + path }

func writeLocal(abs string, data []byte, mod time.Time) error {
	if err := fsutil.WriteFileAtomic(abs, data, 0o644); err != nil {
		return err
	}
	if !mod.IsZero() {
		_ = os.Chtimes(abs, mod, mod)
	}
	return nil
}

func conflictName(abs, device string) string {
	ext := filepath.Ext(abs)
	return strings.TrimSuffix(abs, ext) + ".conflict-" + device + "-" + time.Now().Format("20060102-150405") + ext
}

// bothSides lists the files here and on the server that p maps, and the keys of either in order.
func bothSides(ctx context.Context, d Deps, p pass) (local map[string]localFile, remote map[string]bmm.SaveItem, order []string, err error) {
	items, err := d.API.List(ctx, p.space)
	if err != nil {
		return nil, nil, nil, err
	}
	local, remote = map[string]localFile{}, map[string]bmm.SaveItem{}
	for _, t := range p.ts {
		for _, f := range scan(t) {
			k := baseKey(f.scope, f.path)
			if _, dup := local[k]; !dup {
				local[k] = f
				order = append(order, k)
			}
		}
	}
	for _, it := range items {
		k := baseKey(it.Scope, it.Path)
		remote[k] = it
		if _, here := local[k]; !here && resolve(p.ts, it.Scope, it.Path) != "" {
			order = append(order, k)
		}
	}
	sort.Strings(order)
	return local, remote, order, nil
}

// Sync reconciles this device's files with the server.
func Sync(ctx context.Context, d Deps) (*Result, error) {
	res := &Result{}
	saves, configs := d.adopt()
	if d.Game == "" || d.Game == config.GameQuake {
		MoveIronwailSaves(d.Cfg, d.State, fsutil.Home(), d.logf)
	}
	if len(saves.ts)+len(configs.ts) == 0 {
		d.logf("No save folders to sync yet (sync some maps and add a source port first)")
		return res, nil
	}
	for _, p := range []pass{saves, configs} {
		if len(p.ts) == 0 {
			continue
		}
		if err := d.sync(ctx, p, res); err != nil {
			return res, err
		}
	}
	d.State.ConfigsSpace = configs.space // every settings file is in its new place
	return res, nil
}

// sync reconciles one half.
func (d Deps) sync(ctx context.Context, p pass, res *Result) error {
	local, remote, order, err := bothSides(ctx, d, p)
	if err != nil {
		return err
	}
	if p.configs {
		res.Settings = len(local)
	} else {
		res.Local = len(local)
	}
	if sum := foundSummary(d.State, local); sum != "" {
		what := "Save files"
		if p.configs {
			what = "Settings files"
		}
		d.logf("%s on this device: %s", what, sum)
	}
	if p.configs && p.first {
		d.logf("Settings now belong to this device alone: they are backed up as %s, and saves stay shared as before", p.space)
	}

	slots := waitingSlots(local, remote, p.bases)
	for _, k := range order {
		if err := ctx.Err(); err != nil {
			return err
		}
		l, hasL := local[k]
		r, hasR := remote[k]
		b, hasB := p.bases[k]
		if waits(slots, k, l, hasL, r, hasR, b, hasB) {
			res.Unchanged++
			continue
		}
		scope, path, _ := strings.Cut(k, "|")
		warn := func(format string, a ...any) {
			msg := fmt.Sprintf(format, a...)
			res.Warnings = append(res.Warnings, msg)
			d.logf("Warning: %s", msg)
		}
		upload := func(ifVersion int64) {
			data, err := os.ReadFile(l.abs)
			if err != nil {
				warn("%s: %v", path, err)
				return
			}
			v, err := d.API.Put(ctx, p.space, scope, path, data, l.mod, ifVersion)
			switch {
			case errors.Is(err, bmm.ErrPrecondition):
				warn("%s changed on the server while syncing; it will be checked next time", path)
			case err != nil:
				warn("%s: upload failed: %v", path, err)
			default:
				if v == 0 {
					v = ifVersion + 1
				}
				p.bases[k] = state.SaveBase{Version: v, SHA256: hashBytes(data)}
				res.Uploaded++
				d.logf("Uploaded %s", path)
			}
		}
		download := func() {
			data, err := d.API.Get(ctx, p.space, scope, path)
			if err != nil {
				warn("%s: download failed: %v", path, err)
				return
			}
			abs := resolve(p.ts, scope, path)
			if abs == "" || hashBytes(data) != r.SHA256 {
				warn("%s: skipped (no local folder or the data did not match)", path)
				return
			}
			mod, _ := time.Parse(time.RFC3339, r.ModifiedAt)
			if err := writeLocal(abs, data, mod); err != nil {
				warn("%s: %v", path, err)
				return
			}
			p.bases[k] = state.SaveBase{Version: r.Version, SHA256: r.SHA256}
			res.Downloaded++
			d.logf("Downloaded %s", path)
		}

		switch {
		case !hasR && hasL:
			upload(0)
		case hasR && !hasL:
			if _, ask := locate(p.ts, scope, path); p.first {
				p.bases[k] = state.SaveBase{Version: r.Version, SHA256: r.SHA256} // from long ago: not wanted
				res.Unchanged++
			} else if hasB || ask {
				res.Unchanged++ // deleted here on purpose; the server keeps its copy
			} else {
				download()
			}
		case l.sha == r.SHA256:
			p.bases[k] = state.SaveBase{Version: r.Version, SHA256: r.SHA256}
			res.Unchanged++
		case p.first:
			upload(r.Version)
		case hasB && b.SHA256 == r.SHA256: // only the local side changed
			upload(r.Version)
		case hasB && b.SHA256 == l.sha && !l.ask: // only the server side changed
			download()
		case l.ask: // the player chooses; no copy goes into a base game's folder
			res.Conflicts++
			warn("%s differs from the backup of %s; choose which to keep", path, scopeTitle(d.State, scope))
		default: // both changed, or two different files met for the first time
			if hasB && b.ConflictSHA == r.SHA256 {
				if b.ConflictFile != "" && fsutil.Exists(b.ConflictFile) {
					res.Conflicts++ // still waiting for the player to choose
					continue
				}
				upload(r.Version) // the conflict copy was removed: keep the local file
				continue
			}
			data, err := d.API.Get(ctx, p.space, scope, path)
			if err != nil || hashBytes(data) != r.SHA256 {
				warn("%s: conflict could not be saved: %v", path, err)
				continue
			}
			cf := conflictName(l.abs, p.space)
			if err := writeLocal(cf, data, time.Time{}); err != nil {
				warn("%s: %v", path, err)
				continue
			}
			nb := b
			nb.ConflictSHA, nb.ConflictFile = r.SHA256, cf
			p.bases[k] = nb
			res.Conflicts++
			warn("%s changed on both sides; the server's copy is saved as %s", path, filepath.Base(cf))
		}
	}
	return nil
}

// Pull copies another device's saves onto this one, or with configs its settings files; there from
// may be this device itself, to bring its backup back. A local file that differs is kept next to
// the new one as <name>.before-pull-<time>. Nothing on the server changes; the next Sync uploads
// the pulled files as this device's.
func Pull(ctx context.Context, d Deps, from string, configs bool) (*Result, error) {
	res := &Result{}
	p, settings := d.adopt()
	if configs {
		p = settings
	}
	if from == "" || from == p.space && !configs {
		return nil, errors.New("pick a different device to pull from")
	}
	if d.Game == "" || d.Game == config.GameQuake {
		MoveIronwailSaves(d.Cfg, d.State, fsutil.Home(), d.logf)
	}
	items, err := d.API.List(ctx, from)
	if err != nil {
		return nil, err
	}
	own := map[string]bmm.SaveItem{}
	if mine, err := d.API.List(ctx, p.space); err == nil {
		for _, it := range mine {
			own[baseKey(it.Scope, it.Path)] = it
		}
	}
	for _, it := range items {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		abs := resolve(p.ts, it.Scope, it.Path)
		if abs == "" {
			continue // a package or port this device does not have, or the other kind of file
		}
		cur, cerr := os.ReadFile(abs)
		if cerr == nil && hashBytes(cur) == it.SHA256 {
			res.Unchanged++
			continue
		}
		warn := func(format string, a ...any) {
			res.Warnings = append(res.Warnings, it.Path+": "+fmt.Sprintf(format, a...))
		}
		data, err := d.API.Get(ctx, from, it.Scope, it.Path)
		if err != nil || hashBytes(data) != it.SHA256 {
			warn("download failed")
			continue
		}
		if configs && from != p.space {
			var ok bool
			if data, ok = foreign(it.Scope, it.Path, data, cur); !ok {
				continue
			}
			if cerr == nil && string(data) == string(cur) {
				res.Unchanged++
				continue
			}
		}
		if cerr == nil {
			if err := setAside(abs); err != nil {
				warn("%v", err)
				continue
			}
		}
		mod, _ := time.Parse(time.RFC3339, it.ModifiedAt)
		if err := writeLocal(abs, data, mod); err != nil {
			warn("%v", err)
			continue
		}
		// Treat this device's own server copy as the agreed base, so the next Sync sees a
		// plain local change and uploads the pulled file instead of reporting a conflict.
		k := baseKey(it.Scope, it.Path)
		if o, ok := own[k]; ok {
			p.bases[k] = state.SaveBase{Version: o.Version, SHA256: o.SHA256}
		} else {
			delete(p.bases, k)
		}
		res.Downloaded++
		d.logf("Copied %s (%s) from %s", it.Path, scopeTitle(d.State, it.Scope), from)
	}
	return res, nil
}

// Pending counts what a Sync would do right now.
type Pending struct {
	ToUpload, ToDownload, Conflicts int        // files
	Items                           []Conflict // what the player has to settle (Settle)
}

// None reports whether the two sides already agree.
func (p Pending) None() bool { return p.ToUpload == 0 && p.ToDownload == 0 && p.Conflicts == 0 }

// Check compares this device's files with the server without changing anything on either side
// or in the saved state.
func Check(ctx context.Context, d Deps) (Pending, error) {
	var p Pending
	list := conflictList{}
	saves, configs := d.passes()
	for _, half := range []pass{saves, configs} {
		if len(half.ts) == 0 {
			continue
		}
		if err := d.check(ctx, half, &p, list); err != nil {
			return p, err
		}
	}
	p.Items = list.sorted()
	return p, nil
}

func (d Deps) check(ctx context.Context, half pass, p *Pending, list conflictList) error {
	local, remote, keys, err := bothSides(ctx, d, half)
	if err != nil {
		return err
	}
	slots := waitingSlots(local, remote, half.bases)
	for _, k := range keys {
		if err := ctx.Err(); err != nil {
			return err
		}
		l, hasL := local[k]
		r, hasR := remote[k]
		b, hasB := half.bases[k]
		before := p.Conflicts
		switch {
		case waits(slots, k, l, hasL, r, hasR, b, hasB):
		case !hasR && hasL:
			p.ToUpload++
		case hasR && !hasL:
			if _, ask := locate(half.ts, r.Scope, r.Path); !hasB && !ask && !half.first {
				p.ToDownload++
			}
		case l.sha == r.SHA256:
		case half.first, hasB && b.SHA256 == r.SHA256:
			p.ToUpload++
		case hasB && b.SHA256 == l.sha && !l.ask:
			p.ToDownload++
		default:
			if l.ask || unsettled(l, r.SHA256, b, hasB) {
				p.Conflicts++
			} else {
				p.ToUpload++ // the conflict copy was removed: the local file will win
			}
		}
		if hasL && hasR && l.sha != r.SHA256 {
			mod, _ := time.Parse(time.RFC3339, r.ModifiedAt)
			list.add(d.State, l, mod, p.Conflicts > before)
		}
	}
	return nil
}
