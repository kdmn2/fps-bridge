// Package config loads and saves fps-bridge's own settings.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"fps-bridge/internal/couchdoom"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
)

type Config struct {
	ServerURL         string `json:"server_url"`          // e.g. http://192.168.1.10:8080
	Token             string `json:"token"`               // read-only API bearer token
	LibraryDir        string `json:"library_dir"`         // where downloaded files live
	OptionsPath       string `json:"options_path"`        // DoomRunnerPlus options.json, only read by the one-time import
	CouchDoomStateDir string `json:"couchdoom_state_dir"` // folder holding couch-doom's descriptions.json
	CouchDoomPath     string `json:"couchdoom_path"`      // couch-doom program the Open button starts
	SavesDir          string `json:"saves_dir"`           // where saves go; may use ~, <package> and <port>; empty = <library>/saves/<package>/<port>
	SavesToken        string `json:"saves_token"`         // bearer token of the server's saves API; empty = save sync off
	DeviceID          string `json:"device_id"`           // name of this device on the server (a-z, 0-9, -); empty = host name
	// SaveSpace is where saves sync: "" or "shared" = one space all devices share (the
	// server device "shared"), "device" = this device's own space (DeviceID), as before.
	SaveSpace     string `json:"save_space,omitempty"`
	AutoSyncSaves bool   `json:"auto_sync_saves"` // sync saves each time the bridge opens
	// VerifyFiles makes every sync check installed maps and mods against the server (file
	// hashes, unpacked files) and repair what differs. Off: a release already installed is
	// trusted as long as its files are there.
	VerifyFiles bool   `json:"verify_files,omitempty"`
	UIPercent   int    `json:"ui_percent"`   // window size adjustment in %, 0 = automatic only
	SharedSaves bool   `json:"shared_saves"` // true: all maps share the engine's save folder
	IWADDir     string `json:"iwad_dir"`     // folder with the IWADs
	Ports       []Port `json:"ports"`        // source ports (standalone mode and launcher settings)
	Launch      Launch `json:"launch"`
	DefaultIWAD string `json:"default_iwad"`   // IWAD file name used when a map names none; empty = DOOM2.WAD
	Engine      string `json:"engine"`         // engine name or id for new presets; empty = automatic
	Listen      string `json:"listen"`         // local UI address
	Section     string `json:"preset_section"` // separator title that owns bridge presets
	Game        string `json:"game"`           // mode shown last: a game family, "doom" by default
	Quake       Quake  `json:"quake"`          // Quake mode's own settings
	// Games holds the settings of the other games (quake2, halflife, build), by family id.
	Games map[string]*Quake `json:"games,omitempty"`
	// HiddenGames are games left out of the library (not owned, not wanted): not shown, not synced.
	HiddenGames []string `json:"hidden_games,omitempty"`
}

// Shown reports whether game is in the library (see HiddenGames).
func (c Config) Shown(game string) bool {
	for _, h := range c.HiddenGames {
		if h == game {
			return false
		}
	}
	return true
}

// ShownGames lists the games in the library, in display order.
func (c Config) ShownGames() []string {
	var out []string
	for _, g := range AllGames {
		if c.Shown(g) {
			out = append(out, g)
		}
	}
	return out
}

// Quake holds one game's settings, kept apart from Doom's: Quake's (Config.Quake) and those of
// the other games (Config.Games). The name predates the other games.
type Quake struct {
	BaseDir string       `json:"basedir"` // base folder: the one holding the base game folder (id1, baseq2, valve); mods go beside it
	Port    string       `json:"port"`    // name of the port Play uses; empty = the first usable one
	Args    string       `json:"args"`    // extra command line for every launch
	Ports   []quake.Port `json:"ports"`   // ports found on this device or added by hand
	// DataDirs are, for Build, the folders holding each base game's data (DUKE3D.GRP, BLOOD.RFF),
	// by base game slug.
	DataDirs map[string]string `json:"data_dirs,omitempty"`
}

// Game modes: the game families (the server's docs/GAMES.md).
const (
	GameDoom     = "doom"
	GameQuake    = "quake"
	GameQuake2   = "quake2"
	GameHalfLife = "halflife"
	GameBuild    = "build"
)

// AllGames lists the games in display order.
var AllGames = []string{GameDoom, GameQuake, GameQuake2, GameHalfLife, GameBuild}

// GameTitle is a game's display name.
func GameTitle(g string) string {
	switch g {
	case GameQuake:
		return "Quake"
	case GameQuake2:
		return "Quake II"
	case GameHalfLife:
		return "Half-Life"
	case GameBuild:
		return "Build"
	}
	return "Doom"
}

// ParseGame normalises a mode name; anything unknown is Doom.
func ParseGame(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, g := range AllGames {
		if s == g {
			return g
		}
	}
	return GameDoom
}

// Settings returns game's settings (Quake's for "quake"), creating them when missing. Doom has
// none here (its settings are the top-level fields).
func (c *Config) Settings(game string) *Quake {
	if game == GameQuake {
		return &c.Quake
	}
	if c.Games == nil {
		c.Games = map[string]*Quake{}
	}
	if c.Games[game] == nil {
		c.Games[game] = &Quake{}
	}
	return c.Games[game]
}

// Clone returns a copy that shares nothing changeable with c's per-game settings, so it can be
// changed while c is still read elsewhere.
func (c Config) Clone() Config {
	if c.Games != nil {
		g := make(map[string]*Quake, len(c.Games))
		for k, v := range c.Games {
			if v != nil {
				cp := *v
				cp.Ports = append([]quake.Port(nil), v.Ports...)
				if v.DataDirs != nil {
					cp.DataDirs = make(map[string]string, len(v.DataDirs))
					for dk, dv := range v.DataDirs {
						cp.DataDirs[dk] = dv
					}
				}
				g[k] = &cp
			}
		}
		c.Games = g
	}
	c.Quake.Ports = append([]quake.Port(nil), c.Quake.Ports...)
	c.Ports = append([]Port(nil), c.Ports...)
	c.HiddenGames = append([]string(nil), c.HiddenGames...)
	return c
}

// For returns a copy of game's settings without creating anything; use Settings to change them.
func (c Config) For(game string) Quake { return c.settingsOf(game) }

// settingsOf is Settings without creating anything.
func (c Config) settingsOf(game string) Quake {
	if game == GameDoom {
		return c.doomSettings()
	}
	if game == GameQuake {
		return c.Quake
	}
	if g := c.Games[game]; g != nil {
		return *g
	}
	return Quake{}
}

// QuakePortByID returns the configured, usable Quake port named by id (see PortByID).
func (c Config) QuakePortByID(id string) (*quake.Port, error) { return c.PortByID(GameQuake, id) }

// PortByID returns game's configured, usable port named by id (see quake.Port.Matches); an
// empty id means the default one (GamePort).
func (c Config) PortByID(game, id string) (*quake.Port, error) {
	gs := c.settingsOf(game)
	if strings.TrimSpace(id) == "" {
		if p := c.GamePort(game); p != nil {
			return p, nil
		}
		return nil, fmt.Errorf("no %s source port found; add one under Source ports, %s", GameTitle(game), GameTitle(game))
	}
	for i := range gs.Ports {
		p := &gs.Ports[i]
		if p.Matches(id) {
			if prob := p.Problem(); prob != "" {
				return nil, errors.New(p.Name + ": " + prob)
			}
			return p, nil
		}
	}
	var names []string
	for _, p := range gs.Ports {
		names = append(names, p.Label())
	}
	if len(names) == 0 {
		names = []string{"none"}
	}
	return nil, fmt.Errorf("no %s port %q; configured: %s", GameTitle(game), id, strings.Join(names, ", "))
}

// PortByKey returns game's usable port with a port key (Slug of its name), nil when this device
// has none.
func (c Config) PortByKey(game, key string) *quake.Port {
	if key == "" {
		return nil
	}
	gs := c.settingsOf(game)
	for i := range gs.Ports {
		if p := &gs.Ports[i]; Slug(p.Name) == key && p.Problem() == "" {
			return p
		}
	}
	return nil
}

// QuakePort returns the port Quake's Play uses (see GamePort).
func (c Config) QuakePort() *quake.Port { return c.GamePort(GameQuake) }

// GamePort returns the port game's Play uses: the chosen one if it is usable, else the first
// usable one (they are kept in order of preference). Nil if there is none.
func (c Config) GamePort(game string) *quake.Port {
	gs := c.settingsOf(game)
	var first *quake.Port
	for i := range gs.Ports {
		p := &gs.Ports[i]
		if p.Problem() != "" {
			continue
		}
		if gs.Port != "" && strings.EqualFold(p.Name, gs.Port) || gs.Port == p.Label() {
			return p
		}
		if first == nil {
			first = p
		}
	}
	return first
}

// Port is a source port fps-bridge knows about: found on this device or added by hand.
type Port struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Family    string `json:"family"`         // DoomRunner family: ZDoom, PrBoom, MBF, ChocolateDoom, EDGE, KEX
	ConfigDir string `json:"config_dir"`     // the port's own config/data folder, may be empty
	Hidden    bool   `json:"hidden"`         // not offered as a launcher in couch-doom
	Args      string `json:"args"`           // extra command line for presets launched with this port
	Env       string `json:"env"`            // KEY=VALUE pairs separated by spaces
	Compat    string `json:"compat"`         // compatibility mode number; empty keeps the preset's own
	Gyro      bool   `json:"gyro,omitempty"` // see quake.Port.Gyro
}

// Launch holds launch settings applied to the launcher files fps-bridge writes. A zero or
// empty value means "leave what is already there"; a ticked box forces the option on.
type Launch struct {
	Prefix       string `json:"prefix"` // command put in front of the port, e.g. "gamemoderun"
	Args         string `json:"args"`   // extra command line for every launch
	Env          string `json:"env"`    // KEY=VALUE pairs separated by spaces
	ResX         int    `json:"res_x"`
	ResY         int    `json:"res_y"`
	Monitor      int    `json:"monitor"` // 1-based display number; 0 keeps the default
	ShowFPS      bool   `json:"show_fps"`
	PistolStart  bool   `json:"pistol_start"`
	FastMonsters bool   `json:"fast_monsters"`
	Respawn      bool   `json:"respawn"`
	Cheats       bool   `json:"cheats"`
	NoMonsters   bool   `json:"no_monsters"`
	NoMusic      bool   `json:"no_music"`
	NoSFX        bool   `json:"no_sfx"`
	NoSound      bool   `json:"no_sound"`
}

// ParseEnv reads "A=1 B=2" into a map; words without "=" are ignored.
func ParseEnv(text string) map[string]string {
	out := map[string]string{}
	for _, w := range strings.Fields(text) {
		if k, v, ok := strings.Cut(w, "="); ok && k != "" {
			out[k] = v
		}
	}
	return out
}

// StandalonePath is the presets file fps-bridge keeps itself.
func (c Config) StandalonePath() string {
	return filepath.Join(c.LibraryDir, "launchers", "doom-bridge.json")
}

// PortByName finds a configured port, ignoring case.
func (c Config) PortByName(name string) *Port {
	for i := range c.Ports {
		if strings.EqualFold(c.Ports[i].Name, name) {
			return &c.Ports[i]
		}
	}
	return nil
}

// DefaultPath is where the config lives unless --config says otherwise.
func DefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = filepath.Join(fsutil.Home(), ".config")
	}
	return filepath.Join(dir, "fps-bridge", "config.json")
}

// MigrateLegacyDirs moves the config and state folders used before the rename from doom-bridge to
// fps-bridge (~/.config/doom-bridge, ~/.local/share/doom-bridge) to their new names, unless the new
// folders already exist. It returns what it moved, for logging.
func MigrateLegacyDirs() (moved []string) {
	newCfg := filepath.Dir(DefaultPath())
	pairs := [][2]string{
		{filepath.Join(filepath.Dir(newCfg), "doom-bridge"), newCfg},
		{filepath.Join(filepath.Dir(DataDir()), "doom-bridge"), DataDir()},
	}
	for _, p := range pairs {
		if !fsutil.Exists(p[0]) || fsutil.Exists(p[1]) {
			continue
		}
		if err := os.Rename(p[0], p[1]); err == nil {
			moved = append(moved, p[0]+" -> "+p[1])
		}
	}
	return moved
}

// DataDir is where fps-bridge keeps its own state.
func DataDir() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "fps-bridge")
	}
	return filepath.Join(fsutil.Home(), ".local", "share", "fps-bridge")
}

// Load reads path; a missing file yields defaults.
func Load(path string) (*Config, error) {
	c := &Config{}
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(data, c); err != nil {
			return nil, err
		}
	}
	c.ApplyDefaults()
	return c, nil
}

// Save writes the config with owner-only permissions (it holds the token).
func (c *Config) Save(path string) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, append(data, '\n'), 0o600)
}

func (c *Config) ApplyDefaults() {
	home := fsutil.Home()
	c.ServerURL = strings.TrimRight(strings.TrimSpace(c.ServerURL), "/")
	if c.LibraryDir == "" {
		c.LibraryDir = filepath.Join(home, "Games", "fps-bridge")
		if legacy := filepath.Join(home, "Games", "doom-bridge"); fsutil.Exists(legacy) && !fsutil.Exists(c.LibraryDir) {
			c.LibraryDir = legacy // downloads made before the rename stay where they are
		}
	}
	c.SavesToken = strings.TrimSpace(c.SavesToken)
	c.DeviceID = Slug(c.DeviceID)
	if c.DeviceID == "" {
		host, _ := os.Hostname()
		c.DeviceID = Slug(host)
	}
	if c.DeviceID == "" || c.DeviceID == SharedSaveSpace { // that one is every device's
		c.DeviceID = "device"
	}
	if c.Listen == "" {
		c.Listen = "127.0.0.1:8765"
	}
	if c.Section == "" {
		c.Section = "FPS Bridge"
	}
	c.Game = ParseGame(c.Game)
	c.moveVkQuake2()
	for _, g := range []string{GameQuake, GameQuake2, GameHalfLife} {
		gs := c.settingsOf(g)
		bd := strings.TrimSpace(gs.BaseDir)
		if bd == "~" || strings.HasPrefix(bd, "~/") {
			bd = filepath.Join(home, strings.TrimPrefix(bd, "~"))
		}
		if bd == "" {
			if found := quake.SpecFor(g).FindBaseDirs(home); len(found) > 0 {
				bd = found[0]
			}
		}
		if bd != gs.BaseDir {
			c.Settings(g).BaseDir = bd
		}
	}
	if c.OptionsPath == "" {
		for _, p := range []string{
			filepath.Join(home, ".local/share/DoomRunner/options.json"),
			filepath.Join(home, ".var/app/io.github.Youda008.DoomRunner/data/DoomRunner/options.json"),
			filepath.Join(home, ".var/app/io.github.Youda008.DoomRunner/.local/share/DoomRunner/options.json"),
		} {
			if fsutil.Exists(p) {
				c.OptionsPath = p
				break
			}
		}
	}
	// A state folder that is set (or found) says where couch-doom lives: its program sits beside it.
	if c.CouchDoomStateDir != "" && (c.CouchDoomPath == "" || !fsutil.Exists(c.CouchDoomPath)) {
		if exe := couchdoom.LocateNear(c.CouchDoomStateDir); exe != "" {
			c.CouchDoomPath = exe
		}
	}
	if c.CouchDoomStateDir == "" || c.CouchDoomPath == "" || !fsutil.Exists(c.CouchDoomPath) {
		exe, state := couchdoom.Locate(home, filepath.SplitList(os.Getenv("PATH")))
		if c.CouchDoomPath == "" || !fsutil.Exists(c.CouchDoomPath) {
			c.CouchDoomPath = exe
		}
		if c.CouchDoomStateDir == "" {
			c.CouchDoomStateDir = state
		}
	}
}

// SaveDir returns the folder for a package's saved games under a source port. SavesDir may use
// ~ and the placeholders <package> and <port>; without any placeholder it is a root that gets
// <package>/<port> appended. Empty means <library>/saves/<package>/<port>.
func (c Config) SaveDir(pkg, port string) string {
	t := strings.TrimSpace(c.SavesDir)
	if t == "" {
		t = filepath.Join(c.LibraryDir, "saves")
	}
	if t == "~" || strings.HasPrefix(t, "~/") {
		t = filepath.Join(fsutil.Home(), strings.TrimPrefix(t, "~"))
	}
	if !strings.Contains(t, "<package>") && !strings.Contains(t, "<port>") {
		t = filepath.Join(t, "<package>", "<port>")
	}
	t = strings.ReplaceAll(t, "<package>", fsutil.SafeName(pkg))
	if port == "" {
		t = strings.ReplaceAll(t, "<port>", "default")
	}
	return filepath.Clean(strings.ReplaceAll(t, "<port>", fsutil.SafeName(port)))
}

// Slug turns a name into the lowercase letters, digits and hyphens the saves API accepts as a
// device or port key (at most 40 characters). It may return an empty string.
func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if !dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 40 {
		out = strings.Trim(out[:40], "-")
	}
	return out
}

// SharedSaveSpace is the saves API device every device syncs with in shared mode.
const SharedSaveSpace = "shared"

// SaveSpaceID is the saves API device id saves sync with: "shared" unless the per-device space
// was chosen.
func (c Config) SaveSpaceID() string {
	if c.SaveSpace == "device" {
		return c.DeviceID
	}
	return SharedSaveSpace
}

// SetDataDirs records Build data folders by base game slug (see GameSettings.DataDirs).
func (c *Config) SetDataDirs(game string, dirs map[string]string) {
	if len(dirs) == 0 {
		return
	}
	gs := c.Settings(game)
	if gs.DataDirs == nil {
		gs.DataDirs = map[string]string{}
	}
	for slug, dir := range dirs {
		gs.DataDirs[slug] = dir
	}
}

// moveVkQuake2 puts vkQuake2 on Quake II's list: up to v0.23.0 its AppImage was taken for version
// 2 of Quake's vkQuake.
func (c *Config) moveVkQuake2() {
	var kept, moved []quake.Port
	for _, p := range c.settingsOf(GameQuake).Ports {
		if p.Path != "" && quake.Quake2.KnownPort(filepath.Base(p.Path)) == quake.VkQuake2 {
			moved = append(moved, quake.Port{Name: quake.VkQuake2, Path: p.Path})
		} else {
			kept = append(kept, p)
		}
	}
	if len(moved) == 0 {
		return
	}
	q1, q2 := c.Settings(GameQuake), c.Settings(GameQuake2)
	q1.Ports = kept
	for _, m := range moved {
		if !slices.ContainsFunc(q2.Ports, func(p quake.Port) bool { return p.Path == m.Path }) {
			q2.Ports = append(q2.Ports, m)
		}
	}
	if !slices.ContainsFunc(kept, func(p quake.Port) bool { return p.Label() == q1.Port }) {
		q1.Port = "" // it was the one chosen for Quake
	}
}
