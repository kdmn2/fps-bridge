// Package state remembers what fps-bridge installed so it can update and clean up.
package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"fps-bridge/internal/fsutil"
)

// Package is one synced Doom map: what a port loads, and the files it brought.
type Package struct {
	Title     string   `json:"title,omitempty"`
	Port      string   `json:"port,omitempty"` // port key the server names for the package
	ReleaseID string   `json:"release_id"`
	IWAD      string   `json:"iwad,omitempty"`
	Files     []string `json:"files,omitempty"`     // in load order
	BaseIWAD  string   `json:"base_iwad,omitempty"` // the original's IWAD, when IWAD is an add-on (Deathkings: Hexen's)
	Dirs      []string `json:"dirs"`                // library directories used by this package
}

// DoomGame is a game on Doom's engine chosen to be played on its own, without a map.
type DoomGame struct {
	Title    string `json:"title"`
	IWAD     string `json:"iwad"`
	BaseIWAD string `json:"base_iwad,omitempty"` // as in Package
}

// SaveBase is what the last successful save sync agreed on for one file.
type SaveBase struct {
	Version      int64  `json:"version"`
	SHA256       string `json:"sha256"`
	ConflictSHA  string `json:"conflict_sha,omitempty"`  // server hash saved as a conflict copy
	ConflictFile string `json:"conflict_file,omitempty"` // where that copy is
}

// QuakePackage is one package of a gamedir game (Quake, Quake II, Half-Life) installed as a
// gamedir in that game's base folder.
type QuakePackage struct {
	Game      string `json:"game,omitempty"` // family: "" or "quake", "quake2", "halflife"
	Title     string `json:"title"`
	ReleaseID string `json:"release_id"`
	BaseDir   string `json:"basedir"`             // Quake base folder it was installed into
	Gamedir   string `json:"gamedir"`             // folder below BaseDir
	BaseGame  string `json:"base_game,omitempty"` // base game slug: quake, hipnotic, rogue
	StartMap  string `json:"start_map,omitempty"`
	// AddonOf is, for maps installed into the folder of the mod they need (Gamedir is that mod's
	// folder), that mod's package id; "" for a package with a folder of its own.
	AddonOf string `json:"addon_of,omitempty"`
	// Port is the source port the server's admin chose for the package (a port key), "" for none.
	Port  string   `json:"port,omitempty"`
	Files []string `json:"files"` // installed files, slash-separated, relative to the gamedir
	Dirs  []string `json:"dirs"`  // download cache folders used by this package
}

type State struct {
	Saves map[string]SaveBase `json:"saves,omitempty"` // by "scope|path"
	// SavesSpace is the saves API device Saves belong to; "" = the device's own id (state
	// written before the shared space existed).
	SavesSpace string `json:"saves_space,omitempty"`
	// Configs are the settings files' bases, kept apart from the saves' since v0.23, and
	// ConfigsSpace the device id they belong to ("": not synced that way yet).
	Configs      map[string]SaveBase `json:"configs,omitempty"`
	ConfigsSpace string              `json:"configs_space,omitempty"`
	Selected     []string            `json:"selected_collections"`
	Packages     map[string]Package  `json:"packages"`             // by packageId
	DoomGames    map[string]DoomGame `json:"doom_games,omitempty"` // by the server's game slug
	// Quake mode keeps its own choice of collections and its own installs.
	QuakeSelected []string                `json:"quake_selected_collections,omitempty"`
	Quake         map[string]QuakePackage `json:"quake_packages,omitempty"` // by packageId, every gamedir game
	// Build are the Build engine packages downloaded, by packageId.
	Build map[string]BuildPackage `json:"build_packages,omitempty"`
	// GameSelected are the other games' choices of collections, by family id.
	GameSelected map[string][]string `json:"game_selected_collections,omitempty"`
	// NoMusic are the base games' music ZIPs on the server (SHA-256) the player did not want.
	NoMusic []string `json:"no_music,omitempty"`
	// CouchDoomKeys and Groups are what bridges up to v0.29 wrote for couch-doom: the maps in its
	// descriptions.json and the titles in the presets file. Kept until that is taken out again.
	CouchDoomKeys []string `json:"couchdoom_keys,omitempty"`
	Groups        []string `json:"groups,omitempty"`

	mapPorts map[string]MapPort
	path     string
}

func Load(dir string) (*State, error) {
	s := &State{Packages: map[string]Package{}, Quake: map[string]QuakePackage{}, Build: map[string]BuildPackage{}, path: filepath.Join(dir, "state.json")}
	// Without that record every map just starts with the game's port.
	s.mapPorts, _ = loadMapPorts(dir)
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, s); err != nil {
		return nil, err
	}
	if s.Packages == nil {
		s.Packages = map[string]Package{}
	}
	if bytes.Contains(data, []byte(`"preset"`)) || bytes.Contains(data, []byte(`"desc_key"`)) { // written by v0.29 or before
		if err := s.fromPresets(data); err != nil {
			return nil, err
		}
	}
	if s.Quake == nil {
		s.Quake = map[string]QuakePackage{}
	}
	if s.Build == nil {
		s.Build = map[string]BuildPackage{}
	}
	return s, nil
}

func (s *State) Save() error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(s.path, data, 0o644)
}

// GameOf is the family of an installed gamedir package ("quake" for entries written before the
// other games).
func (p QuakePackage) GameOf() string {
	if p.Game == "" {
		return "quake"
	}
	return p.Game
}

// SelectedFor returns game's chosen collections.
func (s *State) SelectedFor(game string) []string {
	switch game {
	case "", "doom":
		return s.Selected
	case "quake":
		return s.QuakeSelected
	}
	return s.GameSelected[game]
}

// SetSelected records game's chosen collections.
func (s *State) SetSelected(game string, sel []string) {
	switch game {
	case "", "doom":
		s.Selected = sel
	case "quake":
		s.QuakeSelected = sel
	default:
		if s.GameSelected == nil {
			s.GameSelected = map[string][]string{}
		}
		s.GameSelected[game] = sel
	}
}

// BuildPackage is one Build engine package: its release ZIPs in the library, loaded by the ports
// as group files (nothing is unpacked).
type BuildPackage struct {
	Title     string   `json:"title"`
	ReleaseID string   `json:"release_id"`
	BaseGame  string   `json:"base_game"` // duke3d, blood, sw, ...
	Groups    []string `json:"groups"`    // ZIP paths in load order
	Maps      []string `json:"maps,omitempty"`
	// StartMap is the map the server says to start (manifest layout.startMap), "" = none given.
	StartMap string   `json:"start_map,omitempty"`
	Con      string   `json:"con,omitempty"`
	Def      string   `json:"def,omitempty"`
	Port     string   `json:"port,omitempty"` // the source port chosen on the server (a port key)
	Dirs     []string `json:"dirs"`           // library folders holding Groups
}
