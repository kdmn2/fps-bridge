package syncer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/build"
	"fps-bridge/internal/config"
	"fps-bridge/internal/fetch"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
)

// ensureBaseFiles downloads the base game files the server offers for game (the owner marked
// those games as not sold commercially) when the game is missing on this device. It returns the
// base folder to use: the configured one, else a detected install, else <library>/base/<game>
// once files went there; "" when there is none. Build has its own folder per base game: see
// ensureBuildBaseFiles.
//
// A game can also come as a ZIP with its folder, and with music (see basezip.go); music is offered
// to a game that has none too, after asking.
//
// It only ever adds files: a base game this device already has is left alone, and a file that is
// already there (letter case ignored) is never replaced, so it never changes a copy of the game
// the owner installed.
func ensureBaseFiles(ctx context.Context, d Deps, game string) (string, error) {
	root := d.Cfg.For(game).BaseDir
	if root == "" {
		if sp := quake.SpecFor(game); sp != nil {
			if found := sp.FindBaseDirs(fsutil.Home()); len(found) > 0 {
				root = found[0]
			}
		}
	}
	mine := offeredFor(ctx, d, game)
	if len(mine) == 0 {
		return root, nil
	}
	target := root
	if target == "" {
		target = filepath.Join(d.Cfg.LibraryDir, "base", game)
	}
	got := false
	// Quake's and Quake II's ports open lowercase names; Half-Life's look for any spelling.
	lower := game != config.GameHalfLife
	for _, g := range mine {
		if baseGamePresent(game, target, g) {
			if err := addMusic(ctx, d, target, g, lower); err != nil {
				if ctx.Err() != nil {
					return root, err
				}
				d.logf("Warning: the music of %s: %v", g.Title, err) // the game works without it
			}
			continue
		}
		unpacked, err := installArchives(ctx, d, target, g, lower)
		if err != nil {
			return root, err
		}
		n := 0
		if len(g.Files) > 0 {
			if n, err = downloadBaseFiles(ctx, d, target, g, true); err != nil {
				return root, err
			}
		}
		if baseGamePresent(game, target, g) {
			if err := installMusic(ctx, d, target, g, lower); err != nil {
				return root, err
			}
		}
		got = got || n+unpacked > 0
	}
	if root == "" && (got || anyPresent(game, target, mine)) {
		root = target
	}
	return root, nil
}

// ensureBuildBaseFiles is ensureBaseFiles for Build, where every base game has its own data
// folder (Settings: DUKE3D.GRP, BLOOD.RFF...), the one the sync and the ports look in. A base game
// whose data is found anywhere is left alone; otherwise its files go into its configured data
// folder, else <library>/base/build/<slug>. It returns the data folders to record, by game slug.
func ensureBuildBaseFiles(ctx context.Context, d Deps) (map[string]string, error) {
	mine := offeredFor(ctx, d, config.GameBuild)
	if len(mine) == 0 {
		return nil, nil
	}
	gs := d.Cfg.For(config.GameBuild)
	home := fsutil.Home()
	set := map[string]string{}
	for _, g := range mine {
		bg := build.GameBySlug(g.Slug)
		if bg == nil {
			continue
		}
		if len(build.FindData(bg, gs.DataDirs[bg.Slug], home, nil)) > 0 {
			continue
		}
		// fps-bridge 0.12.0 put the files in the Build base folder; use them where they are.
		if gs.BaseDir != "" && findFile(gs.BaseDir, bg.File) {
			set[bg.Slug] = gs.BaseDir
			continue
		}
		target := gs.DataDirs[bg.Slug]
		if target == "" {
			target = filepath.Join(d.Cfg.LibraryDir, "base", config.GameBuild, fsutil.SafeName(bg.Slug))
		}
		if _, err := installArchives(ctx, d, target, g, false); err != nil {
			return set, err
		}
		if len(g.Files) > 0 {
			if _, err := downloadBaseFiles(ctx, d, target, g, false); err != nil {
				return set, err
			}
		}
		if findFile(target, bg.File) {
			if err := installMusic(ctx, d, target, g, false); err != nil {
				return set, err
			}
		}
		if findFile(target, bg.File) && target != gs.DataDirs[bg.Slug] {
			set[bg.Slug] = target
		}
	}
	return set, nil
}

// offeredFor lists the base games of game the server offers files for (none from older servers).
func offeredFor(ctx context.Context, d Deps, game string) []bmm.BaseGame {
	offered, err := d.Client.BaseGames(ctx)
	if err != nil {
		d.logf("Could not list the server's base game files (%v); going on without them", err)
		return nil
	}
	var mine []bmm.BaseGame
	for _, g := range offered {
		if g.Family == game && len(g.Files)+len(g.Archives) > 0 {
			if g.Title == "" {
				g.Title = g.Slug
			}
			mine = append(mine, g)
		}
	}
	return mine
}

// downloadBaseFiles fetches g's files below target, skipping every file already there (letter
// case ignored). With lower, folders and files it creates get lowercase names, as the Quake
// family's ports open id1/pak0.pak exactly that way on Linux. It returns how many it downloaded.
func downloadBaseFiles(ctx context.Context, d Deps, target string, g bmm.BaseGame, lower bool) (int, error) {
	title := g.Title
	if title == "" {
		title = g.Slug
	}
	d.logf("%s is not on this device; downloading its files from the server into %s", title, target)
	n := 0
	for _, f := range g.Files {
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		rel := f.Path
		if lower {
			rel = strings.ToLower(rel)
		}
		dest, exists, err := resolveCI(target, rel)
		if err != nil {
			d.logf("Skipping %s: %v", f.Path, err)
			continue
		}
		if exists {
			d.logf("%s is already there; kept as it is", f.Path)
			continue
		}
		if _, err := fetch.Ensure(ctx, d.Client, fetch.File{FileID: f.FileID, Name: filepath.Base(dest), Size: f.Size, Sha256: f.Sha256}, filepath.Dir(dest), d.Progress); err != nil {
			return n, fmt.Errorf("downloading %s of %s: %w", f.Path, title, err)
		}
		d.logf("Downloaded %s (%s)", f.Path, fmtSize(f.Size))
		n++
	}
	return n, nil
}

// findFile reports whether dir holds a file named name, letter case ignored.
func findFile(dir, name string) bool {
	_, ok, err := resolveCI(dir, name)
	return err == nil && ok
}

// baseGamePresent reports whether base game g is installed under root.
func baseGamePresent(game, root string, g bmm.BaseGame) bool {
	sp := quake.SpecFor(game)
	if sp == nil {
		return true
	}
	x := &quake.BaseGames{BaseDir: root, Spec: sp}
	_, err := x.FindIn(g.Slug, g.Title, g.BaseDir, g.IdentFile, nil)
	return err == nil
}

func anyPresent(game, root string, gs []bmm.BaseGame) bool {
	for _, g := range gs {
		if baseGamePresent(game, root, g) {
			return true
		}
	}
	return false
}

// resolveCI maps a server path ("id1/pak0.pak") below root onto the disk, matching each existing
// folder or file whatever its letter case, and reports whether the file is already there. Paths
// that climb out of root are refused.
func resolveCI(root, rel string) (string, bool, error) {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") {
		return "", false, errors.New("not a plain relative path")
	}
	cur := root
	segs := strings.Split(rel, "/")
	for i, seg := range segs {
		if seg == "" || seg == "." || seg == ".." {
			return "", false, errors.New("not a plain relative path")
		}
		name := seg
		if ents, err := os.ReadDir(cur); err == nil {
			for _, e := range ents {
				if strings.EqualFold(e.Name(), seg) {
					name = e.Name()
					break
				}
			}
		}
		cur = filepath.Join(cur, name)
		if i == len(segs)-1 {
			_, err := os.Lstat(cur)
			return cur, err == nil, nil
		}
	}
	return cur, false, nil
}

func fmtSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", (n+1023)/1024)
}
