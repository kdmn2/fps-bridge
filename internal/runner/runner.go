// Package runner edits DoomRunnerPlus's options.json, the file couch-doom reads presets from.
//
// The file is handled as generic JSON so keys this program does not know about
// survive unchanged. Only one block of presets, introduced by a separator with a
// fixed title, is ever replaced.
package runner

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"fps-bridge/internal/fsutil"
)

type Doc struct {
	Path string
	root map[string]any
}

type Engine struct{ ID, Name, Path, Family, ConfigDir string }
type IWAD struct{ Name, Path string }

func Load(path string) (*Doc, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber() // keep numbers byte-exact
	var root map[string]any
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if root == nil {
		return nil, fmt.Errorf("%s: not a JSON object", path)
	}
	return &Doc{Path: path, root: root}, nil
}

func obj(m map[string]any, key string) map[string]any {
	v, _ := m[key].(map[string]any)
	return v
}

func str(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// Engines lists configured engines in file order.
func (d *Doc) Engines() []Engine {
	var out []Engine
	list, _ := obj(d.root, "engines")["engine_list"].([]any)
	for _, it := range list {
		m, _ := it.(map[string]any)
		if m == nil || m["separator"] == true || str(m, "id") == "" {
			continue
		}
		out = append(out, Engine{ID: str(m, "id"), Name: str(m, "name"), Path: str(m, "path"), Family: str(m, "family"), ConfigDir: str(m, "config_dir")})
	}
	return out
}

// EngineFor is the engine id for a preset of a game: id when that port plays it, else the first
// that does, else id.
func (d *Doc) EngineFor(id string, g IWADGame) string {
	other := ""
	for _, e := range d.Engines() {
		plays := g.Plays(e.Name, e.Family)
		if plays && e.ID == id {
			return id
		}
		if plays && other == "" {
			other = e.ID
		}
	}
	if other != "" {
		return other
	}
	return id
}

var portName = regexp.MustCompile(`(?i)(uz|gz|vk|lz|z)do+m`)

// PickEngine chooses the engine for new presets.
//
// A configured preferred engine (id or name) must exist: if it does not, an error lists
// the engines that do, instead of silently launching something else. With no preference it
// takes DoomRunnerPlus's default engine, then a ZDoom-family engine that looks like a Doom
// port (uzdoom, gzdoom, ...), then any ZDoom-family engine, then the first engine.
func (d *Doc) PickEngine(preferred string) (string, error) {
	engines := d.Engines()
	if len(engines) == 0 {
		return "", errors.New("no engine is configured in DoomRunnerPlus; add one there first")
	}
	find := func(want string) string {
		for _, e := range engines {
			if strings.EqualFold(e.ID, want) || strings.EqualFold(e.Name, want) {
				return e.ID
			}
		}
		return ""
	}
	if preferred != "" {
		if id := find(preferred); id != "" {
			return id, nil
		}
		var names []string
		for _, e := range engines {
			names = append(names, e.Name)
		}
		return "", fmt.Errorf("engine %q is not in DoomRunnerPlus (available: %s); fix it in Settings", preferred, strings.Join(names, ", "))
	}
	if want := str(obj(d.root, "engines"), "default_engine"); want != "" {
		if id := find(want); id != "" {
			return id, nil
		}
	}
	for _, e := range engines {
		if strings.EqualFold(e.Family, "ZDoom") && (portName.MatchString(e.Name) || portName.MatchString(filepath.Base(e.Path))) {
			return e.ID, nil
		}
	}
	for _, e := range engines {
		if strings.EqualFold(e.Family, "ZDoom") {
			return e.ID, nil
		}
	}
	return engines[0].ID, nil
}

// InheritDefaults copies the gamescope settings from the first preset outside the managed
// block, so bridge presets start the same way the user's own presets do on this device.
func (d *Doc) InheritDefaults(sections []string, preset map[string]any) {
	own := map[string]bool{}
	for _, sec := range sections {
		for _, n := range d.BlockNames(sec) {
			own[n] = true
		}
	}
	presets, _ := d.root["presets"].([]any)
	for _, p := range presets {
		m, _ := p.(map[string]any)
		if m == nil || m["separator"] == true || own[str(m, "name")] {
			continue
		}
		if v, ok := m["use_gamescope"]; ok {
			preset["use_gamescope"] = v
			preset["gamescope_args"] = m["gamescope_args"]
		}
		return
	}
}

// IWADs returns the IWADs DoomRunnerPlus knows: its explicit list, or the files in its IWAD folder.
func (d *Doc) IWADs() []IWAD {
	sec := obj(d.root, "IWADs")
	var out []IWAD
	if auto, _ := sec["auto_update"].(bool); auto {
		dir := str(sec, "directory")
		if dir == "" {
			return nil
		}
		sub, _ := sec["search_subdirs"].(bool)
		filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if e.IsDir() {
				if p != dir && !sub {
					return filepath.SkipDir
				}
				return nil
			}
			switch strings.ToLower(filepath.Ext(p)) {
			case ".wad", ".iwad", ".pk3", ".ipk3", ".pk7", ".ipk7":
				out = append(out, IWAD{Name: e.Name(), Path: p})
			}
			return nil
		})
		return out
	}
	list, _ := sec["IWAD_list"].([]any)
	for _, it := range list {
		m, _ := it.(map[string]any)
		if m == nil || m["separator"] == true || str(m, "path") == "" {
			continue
		}
		out = append(out, IWAD{Name: str(m, "name"), Path: str(m, "path")})
	}
	return out
}

// FindIWAD returns the path of the known IWAD whose file name (or path) equals want,
// ignoring case, or "" if there is none.
func (d *Doc) FindIWAD(want string) string {
	if want == "" {
		return ""
	}
	for _, w := range d.IWADs() {
		if strings.EqualFold(w.Name, want) || strings.EqualFold(w.Path, want) || strings.EqualFold(filepath.Base(w.Path), want) {
			return w.Path
		}
	}
	return ""
}

// DefaultIWAD returns the path of DoomRunnerPlus's default IWAD, if one is set and known.
func (d *Doc) DefaultIWAD() string {
	want := str(obj(d.root, "IWADs"), "default_iwad")
	if want == "" {
		return ""
	}
	for _, w := range d.IWADs() {
		if w.Path == want || w.Name == want {
			return w.Path
		}
	}
	return ""
}

// NewPreset builds a preset with every key DoomRunnerPlus's loader reads. Maps go to
// selected_mappacks and mods to mods; mapsAfterMods mirrors load_maps_after_mods.
func NewPreset(name, engineID, iwadPath string, maps, mods []string, mapsAfterMods bool) map[string]any {
	toList := func(paths []string, mod bool) []any {
		out := make([]any, 0, len(paths))
		for _, p := range paths {
			if mod {
				out = append(out, map[string]any{"path": p, "checked": true})
			} else {
				out = append(out, p)
			}
		}
		return out
	}
	return map[string]any{
		"name":                 name,
		"selected_engine":      engineID,
		"selected_config":      "",
		"selected_IWAD":        iwadPath,
		"selected_mappacks":    toList(maps, false),
		"mods":                 toList(mods, true),
		"load_maps_after_mods": mapsAfterMods,
		"use_gamescope":        false,
		"gamescope_args":       "",
		"alternative_paths": map[string]any{
			"config_dir": "", "demo_dir": "", "save_dir": "", "screenshot_dir": "",
		},
		"additional_args": "",
		"env_vars":        map[string]any{},
	}
}

// storageGroups maps options_storage keys to the per-preset blocks they govern.
var storageGroups = map[string][]string{
	"launch_opts":   {"launch_options", "multiplayer_options"},
	"gameplay_opts": {"gameplay_options"},
	"compat_opts":   {"compatibility_options"},
	"video_opts":    {"video_options"},
	"audio_opts":    {"audio_options"},
}

// FillStorage adds the option blocks DoomRunnerPlus expects inside each preset when the
// user chose "store to preset" (options_storage value 2). The block is copied from the
// first existing preset that has it; compatibility falls back to its neutral default.
func (d *Doc) FillStorage(preset map[string]any) {
	storage := obj(d.root, "options_storage")
	presets, _ := d.root["presets"].([]any)
	for group, keys := range storageGroups {
		if n, _ := storage[group].(json.Number); n.String() != "2" {
			continue
		}
		for _, key := range keys {
			if _, ok := preset[key]; ok {
				continue
			}
			var src any
			for _, p := range presets {
				if m, _ := p.(map[string]any); m != nil && m[key] != nil {
					src = m[key]
					break
				}
			}
			if src == nil && key == "compatibility_options" {
				src = map[string]any{"compat_mode": json.Number("-1"), "compatflags1": json.Number("0"), "compatflags2": json.Number("0")}
			}
			if src != nil {
				preset[key] = deepCopy(src)
			}
		}
	}
}

func deepCopy(v any) any {
	b, _ := json.Marshal(v)
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var out any
	_ = dec.Decode(&out)
	return out
}

func isSeparator(p any) bool {
	m, _ := p.(map[string]any)
	return m != nil && m["separator"] == true
}

func sepTitle(p any) string {
	m, _ := p.(map[string]any)
	return strings.Trim(strings.TrimSpace(str(m, "name")), "-– ")
}

// ReplaceBlock replaces the presets under the separator titled section with the given
// presets, creating the separator at the end if it is absent. Presets outside the block
// are not touched. The block ends at the next separator.
func (d *Doc) ReplaceBlock(section string, presets []map[string]any) {
	old, _ := d.root["presets"].([]any)
	var out []any
	inBlock, found := false, false
	for _, p := range old {
		if isSeparator(p) {
			if sepTitle(p) == section {
				inBlock, found = true, true
				out = append(out, p)
				for _, np := range presets {
					out = append(out, np)
				}
				continue
			}
			inBlock = false
		}
		if inBlock {
			continue
		}
		out = append(out, p)
	}
	if !found {
		out = append(out, map[string]any{"name": "--- " + section + " ---", "separator": true})
		for _, np := range presets {
			out = append(out, np)
		}
	}
	d.root["presets"] = out
}

// Group is one separator and the presets listed under it.
type Group struct {
	Title   string
	Presets []map[string]any
}

// ReplaceGroups removes every block whose separator title is in owned (the separator and
// the presets under it), then appends one block per non-empty group at the end. A group
// whose title matches a separator the user owns (not in owned) gets " (FPS Bridge)"
// appended so the user's own presets are never replaced. It returns the titles written.
func (d *Doc) ReplaceGroups(owned []string, groups []Group) []string {
	own := map[string]bool{}
	for _, t := range owned {
		own[t] = true
	}
	old, _ := d.root["presets"].([]any)
	var out []any
	taken := map[string]bool{}
	skipping := false
	for _, p := range old {
		if isSeparator(p) {
			t := sepTitle(p)
			skipping = own[t]
			if skipping {
				continue
			}
			taken[t] = true
		}
		if skipping {
			continue
		}
		out = append(out, p)
	}
	var titles []string
	for _, g := range groups {
		if len(g.Presets) == 0 {
			continue
		}
		title := strings.TrimSpace(g.Title)
		if title == "" {
			title = "FPS Bridge"
		}
		for taken[title] {
			title += " (FPS Bridge)"
		}
		taken[title] = true
		titles = append(titles, title)
		out = append(out, map[string]any{"name": "--- " + title + " ---", "separator": true})
		for _, np := range g.Presets {
			out = append(out, np)
		}
	}
	d.root["presets"] = out
	return titles
}

// BlockNames returns the names of the presets currently in the block.
func (d *Doc) BlockNames(section string) []string {
	old, _ := d.root["presets"].([]any)
	var names []string
	in := false
	for _, p := range old {
		if isSeparator(p) {
			in = sepTitle(p) == section
			continue
		}
		if in {
			m, _ := p.(map[string]any)
			names = append(names, str(m, "name"))
		}
	}
	return names
}

// Save backs up the current file next to it, then writes the new content atomically.
// Only the three newest backups are kept.
func (d *Doc) Save() error {
	cur, err := os.ReadFile(d.Path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if cur != nil {
		bak := d.Path + ".bridge-" + time.Now().Format("20060102-150405") + ".bak"
		if err := fsutil.WriteFileAtomic(bak, cur, 0o644); err != nil {
			return fmt.Errorf("backup: %w", err)
		}
		pruneBackups(d.Path, 3)
	}
	return d.WriteCopy(d.Path)
}

// WriteCopy writes the document to path without making a backup.
func (d *Doc) WriteCopy(path string) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "    ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(d.root); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, buf.Bytes(), 0o644)
}

// UsesAbsolutePaths reports whether DoomRunnerPlus stores absolute paths, which a copy of the
// file in another folder needs (relative ones resolve against the file's own folder).
func (d *Doc) UsesAbsolutePaths() bool {
	v, _ := d.root["use_absolute_paths"].(bool)
	return v
}

// WithEngine returns a copy of the document in which every preset under the owned separator
// titles launches with engineID. Presets outside those groups are left alone.
func (d *Doc) WithEngine(engineID string, owned []string) *Doc {
	cp := &Doc{Path: d.Path}
	cp.root, _ = deepCopy(d.root).(map[string]any)
	cp.OwnedPresets(owned, func(p map[string]any) { p["selected_engine"] = engineID })
	return cp
}

func pruneBackups(path string, keep int) {
	matches, _ := filepath.Glob(path + ".bridge-*.bak")
	// names embed a sortable timestamp, so lexical order is chronological
	for len(matches) > keep {
		os.Remove(matches[0])
		matches = matches[1:]
	}
}

// BridgePackageKey marks a preset with the package it was made from, so its save folder can
// be worked out again for each source port.
const BridgePackageKey = "bridge_package"

// PortSaveDirs gives the owned presets the save folder dirFor returns for their package and the
// port, and creates it. Presets without the package key (made by an older version) are matched
// by a save folder directly below legacyRoot. Other presets are left alone.
func (d *Doc) PortSaveDirs(port string, dirFor func(pkg, port string) string, legacyRoot string, owned []string) {
	d.OwnedPresets(owned, func(p map[string]any) {
		ap, _ := p["alternative_paths"].(map[string]any)
		pkg, _ := p[BridgePackageKey].(string)
		if pkg == "" && legacyRoot != "" {
			dir, _ := ap["save_dir"].(string)
			if rel, err := filepath.Rel(legacyRoot, filepath.Clean(dir)); dir != "" && err == nil && !strings.HasPrefix(rel, "..") {
				pkg = strings.Split(filepath.ToSlash(rel), "/")[0]
				p[BridgePackageKey] = pkg
			}
		}
		if pkg == "" || ap == nil {
			return
		}
		if dir := dirFor(pkg, port); os.MkdirAll(dir, 0o755) == nil {
			if IsHelion(port) {
				// Helion's command line parser hands every switch it does not know to the switch
				// before it, so DoomRunner's PrBoom-style "-save <dir>" (written straight after
				// "-file") would be loaded as two more WAD files. Its own switch is "-savedir".
				delete(ap, "save_dir")
				delete(ap, "screenshot_dir")
				p["additional_args"] = withSaveDirArg(str(p, "additional_args"), dir)
				return
			}
			ap["save_dir"] = dir
		}
	})
}

// SetSaveDir points a preset's saved games at dir.
func SetSaveDir(preset map[string]any, dir string) {
	ap, _ := preset["alternative_paths"].(map[string]any)
	if ap == nil {
		ap = map[string]any{}
		preset["alternative_paths"] = ap
	}
	ap["save_dir"] = dir
}

// NewDoc returns a fresh DoomRunner-format document that will be written to path. It has no
// engines, IWAD folder or presets yet; every option block starts with DoomRunner's defaults,
// stored globally (one set of options for all presets).
func NewDoc(path string) *Doc {
	obj := func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	return &Doc{Path: path, root: map[string]any{
		"version":               "2.0.8",
		"use_absolute_paths":    true,
		"engines":               obj("default_engine", "", "engine_list", []any{}),
		"IWADs":                 obj("auto_update", true, "default_iwad", "", "directory", "", "search_subdirs", false),
		"options_storage":       obj("launch_opts", 1, "gameplay_opts", 1, "compat_opts", 1, "video_opts", 1, "audio_opts", 1),
		"global_options":        obj("additional_args", "", "cmd_prefix", "", "env_vars", obj()),
		"launch_options":        obj("launch_mode", 0, "map_name", "MAP01", "save_file", ""),
		"gameplay_options":      obj("skill_num", 3, "skill_idx", 2, "no_monsters", false, "fast_monsters", false, "monsters_respawn", false, "pistol_start", false, "allow_cheats", false, "dmflags1", 0, "dmflags2", 0, "dmflags3", 0),
		"compatibility_options": obj("compat_mode", -1, "compatflags1", 0, "compatflags2", 0),
		"video_options":         obj("monitor_idx", 0, "resolution_x", 0, "resolution_y", 0, "show_fps", false),
		"audio_options":         obj("no_sound", false, "no_sfx", false, "no_music", false),
		"presets":               []any{},
	}}
}

// EngineID is a stable DoomRunner-style engine id derived from the engine's name, so presets
// keep pointing at the same engine however often the list is rebuilt.
func EngineID(name string) string {
	sum := sha1.Sum([]byte(strings.ToLower(name)))
	return strings.ToUpper(hex.EncodeToString(sum[:4]))
}

// SetEngines replaces the engine list. Other keys of the engines block are kept.
func (d *Doc) SetEngines(list []Engine) {
	eng := obj(d.root, "engines")
	if eng == nil {
		eng = map[string]any{}
		d.root["engines"] = eng
	}
	items := make([]any, 0, len(list))
	for _, e := range list {
		id := e.ID
		if id == "" {
			id = EngineID(e.Name)
		}
		items = append(items, map[string]any{"id": id, "name": e.Name, "path": e.Path, "family": e.Family, "config_dir": e.ConfigDir, "data_dir": e.ConfigDir})
	}
	eng["engine_list"] = items
}

// SetIWADDir makes DoomRunner list every IWAD in dir.
func (d *Doc) SetIWADDir(dir string) {
	sec := obj(d.root, "IWADs")
	if sec == nil {
		sec = map[string]any{}
		d.root["IWADs"] = sec
	}
	sec["auto_update"] = true
	sec["directory"] = dir
}

// IWADDir returns the IWAD folder DoomRunner scans, or the folder of the first listed IWAD.
func (d *Doc) IWADDir() string {
	sec := obj(d.root, "IWADs")
	if auto, _ := sec["auto_update"].(bool); auto {
		return str(sec, "directory")
	}
	if list := d.IWADs(); len(list) > 0 {
		return filepath.Dir(list[0].Path)
	}
	return ""
}

// SetGlobal sets a key of the global_options block.
func (d *Doc) SetGlobal(key string, val any) {
	g := obj(d.root, "global_options")
	if g == nil {
		g = map[string]any{}
		d.root["global_options"] = g
	}
	g[key] = val
}

// MergeGlobalEnv adds environment variables to global_options.
func (d *Doc) MergeGlobalEnv(env map[string]string) {
	g := obj(d.root, "global_options")
	if g == nil {
		g = map[string]any{}
		d.root["global_options"] = g
	}
	cur, _ := g["env_vars"].(map[string]any)
	if cur == nil {
		cur = map[string]any{}
		g["env_vars"] = cur
	}
	for k, v := range env {
		cur[k] = v
	}
}

// OwnedPresets calls fn for every preset under one of the owned separator titles.
func (d *Doc) OwnedPresets(owned []string, fn func(preset map[string]any)) {
	own := map[string]bool{}
	for _, t := range owned {
		own[t] = true
	}
	in := false
	presets, _ := d.root["presets"].([]any)
	for _, p := range presets {
		if isSeparator(p) {
			in = own[sepTitle(p)]
			continue
		}
		if m, _ := p.(map[string]any); m != nil && in {
			fn(m)
		}
	}
}

// SetOption sets key in an option block (video_options, gameplay_options, ...). Where
// DoomRunner stores that block per preset the owned presets are changed; where it is stored
// globally the global block is.
func (d *Doc) SetOption(block, key string, val any, owned []string) {
	group := ""
	for g, blocks := range storageGroups {
		for _, b := range blocks {
			if b == block {
				group = g
			}
		}
	}
	if fmt.Sprint(obj(d.root, "options_storage")[group]) == "2" { // stored per preset
		d.OwnedPresets(owned, func(p map[string]any) {
			b, _ := p[block].(map[string]any)
			if b == nil {
				b = map[string]any{}
				p[block] = b
			}
			b[key] = val
		})
		return
	}
	b := obj(d.root, block)
	if b == nil {
		b = map[string]any{}
		d.root[block] = b
	}
	b[key] = val
}

// AddPresetArgs appends args to the command line and merges env into the environment of the
// owned presets.
func (d *Doc) AddPresetArgs(owned []string, args string, env map[string]string) {
	d.OwnedPresets(owned, func(p map[string]any) {
		if a := strings.TrimSpace(args); a != "" {
			p["additional_args"] = strings.TrimSpace(str(p, "additional_args") + " " + a)
		}
		if len(env) > 0 {
			cur, _ := p["env_vars"].(map[string]any)
			if cur == nil {
				cur = map[string]any{}
				p["env_vars"] = cur
			}
			for k, v := range env {
				cur[k] = v
			}
		}
	})
}

var saveDirArg = regexp.MustCompile(`(?i)-savedir\s+("[^"]*"|\S+)`)

// withSaveDirArg returns args with a single "-savedir <dir>" switch (any earlier one replaced).
func withSaveDirArg(args, dir string) string {
	args = strings.TrimSpace(saveDirArg.ReplaceAllString(args, ""))
	return strings.TrimSpace(args + ` -savedir "` + dir + `"`)
}

// IsHelion reports whether a port name is Helion, whose command line differs from every DoomRunner
// family: it knows -iwad -file -deh -config -savedir -warp -skill +map -nomonsters -fast -nomusic
// -pistolstart -loadgame +complevel and little else, and treats unknown switches as values.
func IsHelion(port string) bool { return strings.Contains(strings.ToLower(port), "helion") }
