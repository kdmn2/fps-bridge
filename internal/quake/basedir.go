package quake

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fps-bridge/internal/fetch"
	"fps-bridge/internal/fsutil"
)

// findCI returns the entry of dir whose name matches name ignoring case, or "". Original Steam
// and CD installs use names such as Id1/PAK0.PAK.
func findCI(dir, name string) string {
	if p := filepath.Join(dir, name); fsutil.Exists(p) {
		return p
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, e := range ents {
		if strings.EqualFold(e.Name(), name) {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

// IsBaseDir reports whether dir holds a Quake install: an id1 folder with pak0.pak.
func IsBaseDir(dir string) bool { return Quake1.IsBaseDir(dir) }

// IsBaseDir reports whether dir holds the game: its base folder with the identifying file.
func (s *Spec) IsBaseDir(dir string) bool {
	b := findCI(dir, s.BaseFolder)
	return b != "" && isDir(b) && findCI(b, s.IdentFile) != ""
}

// baseDirCandidates are the folders an install is usually in: below home, in Steam libraries
// (also on SD cards) and in the ports' Flatpak data folders.
func (s *Spec) baseDirCandidates(home string) []string {
	var out []string
	for _, p := range s.home {
		out = append(out, filepath.Join(home, p))
	}
	for _, lib := range steamLibraries(home) {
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

// FindBaseDirs lists the Quake base folders found (see Spec.FindBaseDirs).
func FindBaseDirs(home string) []string { return Quake1.FindBaseDirs(home) }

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
// (pak0.pak for Quake); it hashes each folder's file once. Spec nil means Quake.
type BaseGames struct {
	BaseDir string
	Spec    *Spec
	bySum   map[string]string // sha256 -> folder name
	ident   string            // the file bySum was built from
}

func (x *BaseGames) spec() *Spec {
	if x.Spec == nil {
		return &Quake1
	}
	return x.Spec
}

func (x *BaseGames) index() {
	if x.bySum != nil {
		return
	}
	x.bySum = map[string]string{}
	ents, _ := os.ReadDir(x.BaseDir)
	for _, e := range ents {
		if !e.IsDir() && e.Type()&os.ModeSymlink == 0 {
			continue
		}
		pak := findCI(filepath.Join(x.BaseDir, e.Name()), x.ident)
		if pak == "" {
			continue
		}
		if sum, err := fetch.HashFile(pak); err == nil {
			if _, dup := x.bySum[sum]; !dup {
				x.bySum[sum] = e.Name()
			}
		}
	}
}

// Rescan makes the next look hash the files again, after one was replaced.
func (x *BaseGames) Rescan() { x.bySum = nil }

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

// Find locates base game id. With trusted hashes, a folder whose identifying file matches one of
// them is required; without, the slug's usual folder (quake: id1) just has to hold that file.
func (x *BaseGames) Find(id, title string, trusted []string) (BaseGame, error) {
	return x.FindIn(id, title, "", "", trusted)
}

// FindIn is Find with the folder and identifying file the server sent ("" = the spec's usual
// ones).
func (x *BaseGames) FindIn(id, title, folder, ident string, trusted []string) (BaseGame, error) {
	name := title
	if name == "" {
		name = id
	}
	sp := x.spec()
	if folder == "" {
		folder = sp.Folder(id)
	}
	if ident == "" {
		ident = sp.IdentFile
		if folder != sp.BaseFolder && sp.ID == "halflife" {
			ident = "liblist.gam" // expansions have no halflife.wad of their own
		}
	}
	if x.ident != ident {
		x.ident, x.bySum = ident, nil
	}
	if len(trusted) > 0 {
		x.index()
		for _, t := range trusted {
			if f, ok := x.bySum[strings.ToLower(strings.TrimSpace(t))]; ok {
				return BaseGame{ID: id, Folder: f}, nil
			}
		}
		return BaseGame{}, x.mismatch(name, folder, ident)
	}
	dir := findCI(x.BaseDir, folder)
	if dir == "" || findCI(dir, ident) == "" {
		return BaseGame{}, fmt.Errorf("needs %s, but %s has no %s", name, filepath.Join(x.BaseDir, folder), ident)
	}
	return BaseGame{ID: id, Folder: filepath.Base(dir)}, nil
}

// mismatch explains why no trusted hash matched: the usual folder holds another version of the
// identifying file (its hash, ready to add on the server), or the game is not there at all.
func (x *BaseGames) mismatch(name, folder, ident string) error {
	if dir := findCI(x.BaseDir, folder); dir != "" {
		if p := findCI(dir, ident); p != "" {
			for sum, f := range x.bySum {
				if f == filepath.Base(dir) {
					return &WrongVersion{Name: name, Path: p, Sum: sum}
				}
			}
		}
	}
	return fmt.Errorf("needs %s, but %s has no %s (copy the game there, or, if it is not sold "+
		"commercially, store its files on the server's %s page)", name, x.BaseDir,
		filepath.Join(folder, ident), name)
}
