// Package build supports the Build engine games (docs/GAMES.md on the server): Duke Nukem 3D,
// Blood, Shadow Warrior, Redneck Rampage and the rest. Releases are ZIPs the ports load as group
// files, so nothing is unpacked; the base game's data (DUKE3D.GRP, BLOOD.RFF, ...) is found on
// this device and never downloaded.
package build

import (
	"archive/zip"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"fps-bridge/internal/fetch"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
)

// Game is a Build base game.
type Game struct {
	Slug  string
	Title string
	File  string   // the data file that proves the game is there
	Steam []string // steamapps/common folder names
	GOG   []string // usual folder names of other installs (below home and ~/Games)
	Ports []string // ports that run it, in order of preference
	Raze  string   // Raze's switch for the game, "" if none is needed
}

// Games are the Build base games, by slug (the server's base game slugs).
var Games = []Game{
	{Slug: "duke3d", Title: "Duke Nukem 3D", File: "DUKE3D.GRP",
		Steam: []string{"Duke Nukem 3D Twentieth Anniversary World Tour", "Duke Nukem 3D", "Duke Nukem 3D Megaton Edition"},
		GOG:   []string{"Duke Nukem 3D", "Duke Nukem 3D Atomic Edition", "duke3d", "Duke Nukem 3D Twentieth Anniversary World Tour"},
		Ports: []string{"EDuke32", "Raze", "Rednukem"}},
	{Slug: "blood", Title: "Blood", File: "BLOOD.RFF",
		Steam: []string{"Blood", "One Unit Whole Blood", "Blood Fresh Supply"},
		GOG:   []string{"Blood", "One Unit Whole Blood", "Blood Fresh Supply", "blood"},
		Ports: []string{"Raze", "NBlood", "Notblood"}},
	{Slug: "sw", Title: "Shadow Warrior", File: "SW.GRP",
		Steam: []string{"Shadow Warrior Classic", "Shadow Warrior Classic Redux", "Shadow Warrior Original"},
		GOG:   []string{"Shadow Warrior", "Shadow Warrior Classic Complete", "sw"},
		Ports: []string{"Raze", "VoidSW"}},
	{Slug: "redneck", Title: "Redneck Rampage", File: "REDNECK.GRP",
		Steam: []string{"Redneck Rampage"}, GOG: []string{"Redneck Rampage", "redneck"},
		Ports: []string{"Raze", "Rednukem"}},
	{Slug: "ridesagain", Title: "Redneck Rampage Rides Again", File: "REDNECK.GRP",
		Steam: []string{"Redneck Rampage Rides Again"}, GOG: []string{"Redneck Rampage Rides Again"},
		Ports: []string{"Raze", "Rednukem"}},
	{Slug: "nam", Title: "NAM", File: "NAM.GRP",
		Steam: []string{"NAM"}, GOG: []string{"NAM"},
		Ports: []string{"EDuke32", "Raze"}},
	{Slug: "ww2gi", Title: "World War II GI", File: "WW2GI.GRP",
		Steam: []string{"World War II GI"}, GOG: []string{"World War II GI", "WW2GI"},
		Ports: []string{"EDuke32", "Raze"}},
}

// GameBySlug returns a base game, or nil.
func GameBySlug(slug string) *Game {
	for i := range Games {
		if strings.EqualFold(Games[i].Slug, slug) {
			return &Games[i]
		}
	}
	return nil
}

// Runs reports whether port (by name) runs g.
func (g *Game) Runs(port string) bool {
	for _, p := range g.Ports {
		if strings.EqualFold(p, port) {
			return true
		}
	}
	return false
}

// findFile returns dir's entry named name, ignoring case, or "".
func findFile(dir, name string) string {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range ents {
		if !e.IsDir() && strings.EqualFold(e.Name(), name) {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

// candidates are the folders g's data is usually in: Steam libraries (also on SD cards, with the
// "gameroot" and "classic" subfolders of some Steam releases), GOG and Heroic folders.
func (g *Game) candidates(home string) []string {
	var out []string
	subs := []string{"", "gameroot", "gameroot/classic", "classic", "Classic", "data", "Data"}
	for _, lib := range quake.SteamLibraries(home) {
		for _, n := range g.Steam {
			for _, s := range subs {
				out = append(out, filepath.Join(lib, n, s))
			}
		}
	}
	for _, root := range []string{home, filepath.Join(home, "Games"), filepath.Join(home, "Games/gog"),
		filepath.Join(home, "Games/Heroic"), filepath.Join(home, "GOG Games")} {
		for _, n := range g.GOG {
			for _, s := range subs {
				out = append(out, filepath.Join(root, n, s))
			}
		}
	}
	return out
}

// FindData lists the folders holding g's data file, the configured one (if any) first. With
// trusted hashes, only folders whose file matches one of them are kept.
func FindData(g *Game, configured, home string, trusted []string) []string {
	cands := g.candidates(home)
	if configured != "" {
		cands = append([]string{configured}, cands...)
	}
	// Also any folder a little below ~/Games that holds the file.
	fsutil.Walk(filepath.Join(home, "Games"), 4, func(p string) {
		if strings.EqualFold(filepath.Base(p), g.File) {
			cands = append(cands, filepath.Dir(p))
		}
	})
	seen := map[string]bool{}
	var out []string
	for _, c := range cands {
		f := findFile(c, g.File)
		if f == "" {
			continue
		}
		key := c
		if r, err := filepath.EvalSymlinks(c); err == nil {
			key = r
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(trusted) > 0 && !sumMatches(f, trusted) {
			continue
		}
		out = append(out, c)
	}
	return out
}

func sumMatches(file string, trusted []string) bool {
	sum, err := fetch.HashFile(file)
	if err != nil {
		return false
	}
	for _, t := range trusted {
		if strings.EqualFold(sum, t) {
			return true
		}
	}
	return false
}

// Contents is what a release ZIP holds that a launch uses.
type Contents struct {
	Maps []string `json:"maps,omitempty"` // .map files, paths inside the ZIP
	Con  string   `json:"con,omitempty"`  // a top-level .con: the main CON script
	Def  string   `json:"def,omitempty"`  // a top-level .def
}

// Inspect reads a ZIP's entry list.
func Inspect(zipPath string) (Contents, error) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return Contents{}, fmt.Errorf("%s: %w", filepath.Base(zipPath), err)
	}
	defer r.Close()
	var c Contents
	var cons, defs []string
	for _, f := range r.File {
		name := strings.TrimPrefix(f.Name, "./")
		if strings.HasSuffix(name, "/") {
			continue
		}
		ext := strings.ToLower(path.Ext(name))
		top := !strings.Contains(name, "/")
		switch {
		case ext == ".map":
			c.Maps = append(c.Maps, name)
		case ext == ".con" && top:
			cons = append(cons, name)
		case ext == ".def" && top:
			defs = append(defs, name)
		}
	}
	sort.Strings(c.Maps)
	c.Con = pickMain(cons, []string{"game.con", "eduke.con"})
	c.Def = pickMain(defs, []string{"eduke.def", "duke3d.def", "blood.def", "sw.def", "nam.def", "ww2gi.def"})
	return c, nil
}

// MainMap picks the map to start when a package holds several: maps in bonus, extra or backup
// folders are set aside, and of the rest the only one, else the only one named after the package
// (names: its title, its ZIP's name). "" when it stays unclear (a map pack), so the game's menu
// starts and the player picks.
func MainMap(maps []string, names ...string) string {
	if len(maps) == 1 {
		return maps[0]
	}
	var main []string
	for _, m := range maps {
		if !inSideFolder(m) {
			main = append(main, m)
		}
	}
	if len(main) == 1 {
		return main[0]
	}
	var named []string
	for _, m := range main {
		base := plainName(strings.TrimSuffix(path.Base(m), path.Ext(m)))
		for _, n := range names {
			if n = plainName(strings.TrimSuffix(n, path.Ext(n))); n != "" && n == base {
				named = append(named, m)
				break
			}
		}
	}
	if len(named) == 1 {
		return named[0]
	}
	return ""
}

func inSideFolder(m string) bool {
	segs := strings.Split(m, "/")
	for _, s := range segs[:len(segs)-1] {
		switch strings.ToLower(s) {
		case "bonus", "extra", "extras", "backup", "backups", "old", "unused", "test", "beta":
			return true
		}
	}
	return false
}

// plainName keeps only letters and digits, lowercased: "Boom!Op" and "boom op" compare equal.
func plainName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// pickMain returns the one file, or the first of preferred found, or "" when it is unclear.
func pickMain(files, preferred []string) string {
	if len(files) == 1 {
		return files[0]
	}
	for _, p := range preferred {
		for _, f := range files {
			if strings.EqualFold(f, p) {
				return f
			}
		}
	}
	return ""
}

// Launch is one start of a Build port.
type Launch struct {
	Game    *Game
	DataDir string   // folder holding the base game's data file
	Groups  []string // release ZIPs in load order (dependencies first)
	Map     string   // map inside the groups to start, "" = the game's menu
	Con     string   // main CON script inside the groups ("" = the game's)
	Def     string   // .def inside the groups
	Extra   string
}

// Args builds port's command line.
func (l Launch) Args(p quake.Port) []string {
	var args []string
	name := strings.ToLower(p.Name)
	switch {
	case name == "raze":
		// Raze finds installed games itself; the data file picks the game.
		if l.DataDir != "" {
			args = append(args, "-gamegrp", filepath.Join(l.DataDir, filepath.Base(findFile(l.DataDir, l.Game.File))))
		}
		for _, g := range l.Groups {
			args = append(args, "-file", g)
		}
	default:
		// EDuke32 and the ports derived from it: no startup window (fps-bridge already picks the
		// data and the map, and its window is no use with a controller; an eduke32.cfg with
		// ForceSetup = 1 shows it on every start), a search folder, the main group, then the
		// mod's groups, CON and DEF.
		args = append(args, "-nosetup")
		if l.DataDir != "" {
			args = append(args, "-j", l.DataDir)
		}
		if name == "eduke32" || name == "rednukem" {
			if f := findFile(l.DataDir, l.Game.File); f != "" {
				args = append(args, "-gamegrp", filepath.Base(f))
			}
		}
		for _, g := range l.Groups {
			args = append(args, "-g", g)
		}
		if l.Con != "" && (name == "eduke32" || name == "rednukem") {
			args = append(args, "-x", l.Con)
		}
		if l.Def != "" {
			args = append(args, "-h", l.Def)
		}
	}
	args = append(args, strings.Fields(l.Extra)...)
	if l.Map != "" {
		args = append(args, "-map", l.Map)
	}
	return args
}

// Command builds the command that starts port with l.
func Command(p quake.Port, l Launch) (*exec.Cmd, error) {
	if l.DataDir == "" {
		return nil, fmt.Errorf("%s's data (%s) was not found on this device; set its folder in Settings", l.Game.Title, l.Game.File)
	}
	if p.Flatpak != "" {
		args := []string{"run", "--filesystem=" + l.DataDir}
		seen := map[string]bool{}
		for _, g := range l.Groups {
			if d := filepath.Dir(g); !seen[d] {
				seen[d] = true
				args = append(args, "--filesystem="+d+":ro")
			}
		}
		args = append(append(args, p.Flatpak), l.Args(p)...)
		return exec.Command("flatpak", args...), nil
	}
	if prob := p.Problem(); prob != "" {
		return nil, errors.New(p.Name + ": " + prob)
	}
	cmd := exec.Command(p.Path, l.Args(p)...)
	cmd.Dir = l.DataDir
	return cmd, nil
}
