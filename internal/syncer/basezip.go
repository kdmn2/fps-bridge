package syncer

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/fetch"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quakeinstall"
)

// Base games offered as a ZIP: the game's whole folder (Half-Life's valve), or its music.

// addMusic offers the music in the server's ZIPs of g to a player whose game under root has none.
// The answer no is remembered for that ZIP (State.NoMusic).
func addMusic(ctx context.Context, d Deps, root string, g bmm.BaseGame, lower bool) error {
	for _, a := range g.Archives {
		if len(a.Music) == 0 || hasMusic(root, g.BaseDir) {
			continue
		}
		if d.State != nil && slices.Contains(d.State.NoMusic, a.Sha256) {
			d.logf("The server has music for %s; you chose not to have it", g.Title)
			continue
		}
		if d.AskBase == nil {
			d.logf("The server has music for %s, which this device has none of (%s): sync in the FPS Bridge window to add it", g.Title, fmtSize(a.Size))
			continue
		}
		dir := filepath.Join(root, g.BaseDir, "music")
		if !d.AskBase(ctx, BaseQuestion{
			Title: "Add the music of " + g.Title + "?",
			Text: fmt.Sprintf("Your %s has no music files, and the manager has %d (a download of %s). They go into %s. Nothing you have is changed.",
				g.Title, len(a.Music), fmtSize(a.Size), dir),
			Yes: "Add the music", No: "No music",
		}) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.State != nil {
				d.State.NoMusic = append(d.State.NoMusic, a.Sha256)
				if err := d.State.Save(); err != nil {
					d.logf("Could not remember your answer: %v", err)
				}
			}
			continue
		}
		wanted := map[string]bool{}
		for _, m := range a.Music {
			wanted[strings.ToLower(m)] = true
		}
		n, err := unpackBase(ctx, d, root, g, a, lower, func(rel string) bool { return wanted[strings.ToLower(rel)] })
		if err != nil {
			return err
		}
		d.logf("Added %d music files to %s", n, dir)
	}
	return nil
}

const stagePrefix = ".fps-bridge-unpack-"

func globEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(s)
}

var audioFile = map[string]bool{".ogg": true, ".mp3": true, ".flac": true, ".opus": true, ".wav": true}

// hasMusic reports whether the game's music folder holds a sound file.
func hasMusic(root, baseDir string) bool {
	dir, ok, err := resolveCI(root, path.Join(baseDir, "music"))
	if err != nil || !ok {
		return false
	}
	entries, _ := os.ReadDir(dir)
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool { return audioFile[strings.ToLower(filepath.Ext(e.Name()))] })
}

// unpackBase downloads a ZIP of base game g and puts the files keep accepts (nil = all) below
// root where there are none: a file already there is never replaced. Everything is unpacked beside
// its place first, and the file the game is recognised by is moved last, so a sync that stops
// halfway never leaves a game that looks complete. The player's own files in the ZIP are left
// out. It returns how many files it added.
func unpackBase(ctx context.Context, d Deps, root string, g bmm.BaseGame, a bmm.BaseGameArchive, lower bool, keep func(rel string) bool) (int, error) {
	if a.InstallDir != "" && !fs.ValidPath(a.InstallDir) || strings.ContainsAny(a.InstallDir, `\:`) {
		return 0, fmt.Errorf("%s of %s: the server names a folder that cannot be used (%q)", a.Name, g.Title, a.InstallDir)
	}
	cache := filepath.Join(d.Cfg.LibraryDir, "base", ".download")
	d.logf("Downloading %s from the server (%s)", a.Name, fmtSize(a.Size))
	if d.swaps != nil {
		d.swaps.bytes += a.Size
		if d.Total != nil {
			d.Total(d.swaps.bytes)
		}
	}
	zip, err := fetch.Ensure(ctx, d.Client, fetch.File{FileID: a.FileID, Name: a.Sha256[:min(12, len(a.Sha256))] + ".zip", Size: a.Size, Sha256: a.Sha256}, cache, d.Progress)
	if err != nil {
		return 0, fmt.Errorf("downloading %s of %s: %w", a.Name, g.Title, err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return 0, err
	}
	if old, _ := filepath.Glob(filepath.Join(globEscape(root), stagePrefix+"*")); len(old) > 0 {
		for _, o := range old { // of a bridge that was killed while unpacking
			os.RemoveAll(o)
		}
	}
	stage, err := os.MkdirTemp(root, stagePrefix)
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(stage)
	d.logf("Unpacking %s", a.Name)
	files, err := quakeinstall.Unpack(quakeinstall.Source{Zip: zip, Name: a.Name, Root: a.Root}, stage)
	if err != nil {
		return 0, err
	}
	names := newSpellings(root)
	ident := strings.ToLower(path.Join(g.BaseDir, g.IdentFile))
	n, last := 0, ""
	put := func(rel string) error {
		to := path.Join(a.InstallDir, rel)
		if lower {
			to = strings.ToLower(to)
		}
		dest, exists := names.at(to)
		if exists {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(stage, filepath.FromSlash(rel)), dest); err != nil {
			return err
		}
		n++
		return nil
	}
	for _, rel := range files {
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		to := path.Join(a.InstallDir, rel)
		switch {
		case ownFile(to, g.BaseDir), keep != nil && !keep(to):
		case strings.ToLower(to) == ident:
			last = rel
		default:
			if err := put(rel); err != nil {
				return n, err
			}
		}
	}
	if last != "" {
		if err := put(last); err != nil {
			return n, err
		}
	}
	os.Remove(zip)
	os.Remove(cache) // when empty
	return n, nil
}

// ownFile reports a player's own file (saves, settings) in the folder baseDir of a game; the
// server leaves out the same when it counts (its gamezip.Personal).
func ownFile(rel, baseDir string) bool {
	low := strings.ToLower(rel)
	if baseDir != "" {
		low = strings.TrimPrefix(low, strings.ToLower(baseDir)+"/")
	}
	first, _, sub := strings.Cut(low, "/")
	return sub && (first == "save" || first == "saves") || low == "config.cfg"
}

// spellings finds files below root by path, letter case ignored, reading each folder once.
type spellings struct {
	root string
	dirs map[string]map[string]string // folder -> lower-case name -> name on disk
}

func newSpellings(root string) *spellings {
	return &spellings{root: root, dirs: map[string]map[string]string{}}
}

// at is where the slash-separated path rel is or would be, and whether it is there. The names it
// gives out count as there from then on, so "Sound/a" and "sound/b" of a ZIP share a folder.
func (s *spellings) at(rel string) (string, bool) {
	cur, exists := s.root, true
	for _, seg := range strings.Split(rel, "/") {
		names, ok := s.dirs[cur]
		if !ok {
			names = map[string]string{}
			entries, _ := os.ReadDir(cur)
			for _, e := range entries {
				names[strings.ToLower(e.Name())] = e.Name()
			}
			s.dirs[cur] = names
		}
		low := strings.ToLower(seg)
		if exists = names[low] != ""; !exists {
			names[low] = seg
		}
		cur = filepath.Join(cur, names[low])
	}
	return cur, exists
}

// installArchives unpacks g's ZIPs for a game missing under root: the one with the game, then its
// music. Without a ZIP that holds the game it does nothing.
func installArchives(ctx context.Context, d Deps, root string, g bmm.BaseGame, lower bool) (int, error) {
	i := slices.IndexFunc(g.Archives, func(a bmm.BaseGameArchive) bool { return a.Complete })
	if i < 0 {
		return 0, nil
	}
	if fsutil.Exists(root) {
		d.logf("%s is not in %s; getting it from the server", g.Title, root)
	} else {
		d.logf("%s is not on this device; getting it from the server into %s", g.Title, root)
	}
	n, err := unpackBase(ctx, d, root, g, g.Archives[i], lower, nil)
	if err != nil {
		return n, err
	}
	d.logf("%s is ready: %d files unpacked", g.Title, n)
	return n, nil
}

// installMusic unpacks the ZIPs that hold only music for a game the bridge just put there.
func installMusic(ctx context.Context, d Deps, root string, g bmm.BaseGame, lower bool) error {
	for _, a := range g.Archives {
		if a.Complete || len(a.Music) == 0 {
			continue
		}
		if _, err := unpackBase(ctx, d, root, g, a, lower, nil); err != nil {
			return err
		}
	}
	return nil
}
