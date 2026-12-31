package ctl

import (
	"fmt"
	"sort"
	"strings"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/build"
	"fps-bridge/internal/config"
	"fps-bridge/internal/quake"
)

// MissingBase is one base game some of a collection's packages need but this device does not
// have, as far as a quick look can tell (the folder and identifying file are there; a sync still
// checks the trusted hashes).
type MissingBase struct {
	Game     string // family
	BaseGame string // slug: quake, q2xatrix, duke3d, ...
	Title    string // what to call it: "Quake II: The Reckoning"
	Count    int    // packages of the collection that need it
}

// baseTitles names the gamedir families' base games (Build's come from internal/build).
var baseTitles = map[string]string{
	"quake": "Quake", "hipnotic": "Quake: Scourge of Armagon", "rogue": "Quake: Dissolution of Eternity",
	"quake2": "Quake II", "q2xatrix": "Quake II: The Reckoning", "q2rogue": "Quake II: Ground Zero",
	"halflife": "Half-Life", "opfor": "Half-Life: Opposing Force", "bshift": "Half-Life: Blue Shift",
}

// BaseGameTitle returns a base game's display name, or the slug.
func BaseGameTitle(family, slug string) string {
	if family == config.GameBuild {
		if g := build.GameBySlug(slug); g != nil {
			return g.Title
		}
	}
	if t, ok := baseTitles[strings.ToLower(slug)]; ok {
		return t
	}
	return slug
}

// baseFinder answers "is this base game on the device?" from the config, once per game.
type baseFinder struct {
	cfg   config.Config
	home  string
	cache map[string]bool
}

func newBaseFinder(cfg config.Config, home string) *baseFinder {
	return &baseFinder{cfg: cfg, home: home, cache: map[string]bool{}}
}

// found reports whether family's base game slug is present. Doom is not checked here (a map
// without a known game runs on DOOM2.WAD, and its sync says which IWAD is missing), and neither is a family or slug this bridge does not know.
func (f *baseFinder) found(family, slug string) bool {
	if family == config.GameDoom || slug == "" {
		return true
	}
	key := family + "/" + strings.ToLower(slug)
	if v, ok := f.cache[key]; ok {
		return v
	}
	v := true
	switch {
	case family == config.GameBuild:
		if g := build.GameBySlug(slug); g != nil {
			v = len(build.FindData(g, f.cfg.For(family).DataDirs[g.Slug], f.home, nil)) > 0
		}
	case quake.SpecFor(family) != nil:
		spec := quake.SpecFor(family)
		dir := f.cfg.For(family).BaseDir
		if dir == "" || !spec.IsBaseDir(dir) {
			v = false
		} else {
			_, err := (&quake.BaseGames{BaseDir: dir, Spec: spec}).FindIn(slug, "", "", "", nil)
			v = err == nil
		}
	}
	f.cache[key] = v
	return v
}

// markMissing fills each collection's Missing from the packages' base games.
func markMissing(cols []LibraryCollection, pkgs map[string]bmm.ReleasedPackage, found func(family, slug string) bool) {
	for i := range cols {
		count := map[[2]string]int{}
		for _, id := range cols[i].PackageIDs {
			p, ok := pkgs[id]
			if !ok || p.BaseGame == "" || found(p.Family, p.BaseGame) {
				continue
			}
			count[[2]string{p.Family, strings.ToLower(p.BaseGame)}]++
		}
		cols[i].Missing = nil
		for k, n := range count {
			cols[i].Missing = append(cols[i].Missing, MissingBase{Game: k[0], BaseGame: k[1], Title: BaseGameTitle(k[0], k[1]), Count: n})
		}
		sort.Slice(cols[i].Missing, func(a, b int) bool { return cols[i].Missing[a].Title < cols[i].Missing[b].Title })
	}
}

// MissingNote is the one-line note a collection row shows, or "".
func (l LibraryCollection) MissingNote(filter string) string {
	var parts []string
	for _, m := range l.Missing {
		if filter != "" && m.Game != filter {
			continue
		}
		s := m.Title
		if m.Count > 1 {
			s += fmt.Sprintf(" (%d packages)", m.Count)
		}
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		return ""
	}
	return "Missing base game: " + strings.Join(parts, ", ") + ". Those packages are skipped until it is found."
}
