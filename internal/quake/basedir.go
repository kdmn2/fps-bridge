package quake

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"fps-bridge/internal/fetch"
	"fps-bridge/internal/fsutil"
)

// IsBaseDir reports whether dir holds the game: its base folder with the identifying file.
func (s *Spec) IsBaseDir(dir string) bool {
	b := fsutil.FindFold(dir, s.BaseFolder)
	return b != "" && isDir(b) && fsutil.FindFold(b, s.IdentFile) != ""
}

// baseDirCandidates are the folders an install is usually in: below home, in Steam libraries
// (also on SD cards) and in the ports' Flatpak data folders.
func (s *Spec) baseDirCandidates(home string) []string {
	var out []string
	for _, p := range s.home {
		out = append(out, filepath.Join(home, p))
	}
	for _, lib := range SteamLibraries(home) {
		for _, d := range s.steam {
			out = append(out, filepath.Join(lib, d))
		}
	}
	for _, d := range s.FlatpakDataDirs(home) {
		for _, sub := range s.flatpakSubdirs {
			out = append(out, filepath.Join(d, sub))
		}
	}
	return out
}

// FindBaseDirs lists the game's base folders found below home, in Steam libraries and on SD
// cards, best guesses first, without duplicates.
func (s *Spec) FindBaseDirs(home string) []string {
	cands := s.baseDirCandidates(home)
	// Also any folder a little below ~/Games that holds the base game folder.
	for _, root := range []string{filepath.Join(home, "Games"), filepath.Join(home, "GOG Games")} {
		fsutil.Walk(root, 4, func(p string) {
			if strings.EqualFold(filepath.Base(p), s.IdentFile) && strings.EqualFold(filepath.Base(filepath.Dir(p)), s.BaseFolder) {
				cands = append(cands, filepath.Dir(filepath.Dir(p)))
			}
		})
	}
	seen := map[string]bool{}
	var out []string
	for _, c := range cands {
		if !s.IsBaseDir(c) {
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
		out = append(out, c)
	}
	return out
}

// BaseGame says which base game a mod runs on.
type BaseGame struct {
	ID     string // server slug: quake, hipnotic, rogue
	Folder string // its folder below the base folder, e.g. id1
}

// Flag is the command-line switch that loads a mission pack, or "".
func (b BaseGame) Flag() string {
	switch strings.ToLower(b.ID) {
	case "hipnotic":
		return "-hipnotic"
	case "rogue":
		return "-rogue"
	}
	return ""
}

// BaseGames finds base games in one base folder by the SHA-256 of their identifying file
// (pak0.pak for Quake); it hashes a folder's file once, and other folders' only when the
// usual one is not it.
type BaseGames struct {
	BaseDir string
	Spec    *Spec
	ident   string            // the file sums are of
	sums    map[string]string // folder name -> SHA-256 of its ident, "" without one
}

// sum is the SHA-256 of the identifying file in a folder of the base folder.
func (x *BaseGames) sum(folder string) string {
	s, ok := x.sums[folder]
	if !ok {
		if file := fsutil.FindFold(filepath.Join(x.BaseDir, folder), x.ident); file != "" {
			s, _ = fetch.HashFile(file)
		}
		x.sums[folder] = s
	}
	return s
}

// Rescan makes the next look hash the files again, after one was replaced.
func (x *BaseGames) Rescan() { x.sums = map[string]string{} }

// WrongVersion reports that the base game is there with an identifying file that is none of the
// trusted versions.
type WrongVersion struct {
	Name string // the base game's title
	Path string // the identifying file on this device
	Sum  string // its SHA-256
}

func (e *WrongVersion) Error() string {
	return fmt.Sprintf("needs %s, but the %s in %s is a version the server does not list "+
		"(SHA-256 %s): add that hash as trusted on the server's %s page, or set the game folder "+
		"to an install that matches", e.Name, filepath.Base(e.Path), filepath.Dir(e.Path), e.Sum, e.Name)
}

// FindIn locates base game id, in the folder and by the identifying file the server sent ("" = the
// spec's usual ones). With trusted hashes, a folder whose identifying file matches one of them is
// required; without, the usual folder (quake: id1) just has to hold that file.
func (x *BaseGames) FindIn(id, title, folder, ident string, trusted []string) (BaseGame, error) {
	name := title
	if name == "" {
		name = id
	}
	sp := x.Spec
	if folder == "" {
		folder = sp.Folder(id)
	}
	if ident == "" {
		ident = sp.IdentFile
		if folder != sp.BaseFolder && sp.ID == "halflife" {
			ident = "liblist.gam" // expansions have no halflife.wad of their own
		}
	}
	if x.ident != ident || x.sums == nil {
		x.ident = ident
		x.Rescan()
	}
	dir := fsutil.FindFold(x.BaseDir, folder)
	if len(trusted) == 0 {
		if dir == "" || fsutil.FindFold(dir, ident) == "" {
			return BaseGame{}, fmt.Errorf("needs %s, but %s has no %s", name, filepath.Join(x.BaseDir, folder), ident)
		}
		return BaseGame{ID: id, Folder: filepath.Base(dir)}, nil
	}
	is := func(f string) bool {
		sum := x.sum(f)
		return sum != "" && slices.ContainsFunc(trusted, func(t string) bool { return strings.EqualFold(strings.TrimSpace(t), sum) })
	}
	if dir != "" && is(filepath.Base(dir)) {
		return BaseGame{ID: id, Folder: filepath.Base(dir)}, nil
	}
	ents, _ := os.ReadDir(x.BaseDir)
	for _, e := range ents {
		if (e.IsDir() || e.Type()&os.ModeSymlink != 0) && is(e.Name()) {
			return BaseGame{ID: id, Folder: e.Name()}, nil
		}
	}
	// The usual folder holds another version of the file (its hash, ready to add on the server), or
	// the game is not there at all.
	if dir != "" && x.sum(filepath.Base(dir)) != "" {
		return BaseGame{}, &WrongVersion{Name: name, Path: fsutil.FindFold(dir, ident), Sum: x.sum(filepath.Base(dir))}
	}
	return BaseGame{}, fmt.Errorf("needs %s, but %s has no %s (copy the game there, or, if it is not sold "+
		"commercially, store its files on the server's %s page)", name, x.BaseDir,
		filepath.Join(folder, ident), name)
}
