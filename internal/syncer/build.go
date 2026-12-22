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
	"fps-bridge/internal/state"
)

// SyncBuild downloads the selected collections' Build engine packages into the library. The
// ZIPs stay as they are (the ports load them as group files); their maps, CON and DEF are noted
// for Play. A package whose base game's data is not on this device is skipped with a warning.
func SyncBuild(ctx context.Context, d Deps, selected []string) (*Result, error) {
	if d.Cfg.ServerURL == "" || d.Cfg.Token == "" {
		return nil, errors.New("server URL and token are not set")
	}
	if d.State.Build == nil {
		d.State.Build = map[string]state.BuildPackage{}
	}
	logf := d.logf
	res := &Result{}
	// Base game files the server offers (games not sold commercially) come first.
	set, err := ensureBuildBaseFiles(ctx, d)
	if len(set) > 0 {
		d.Cfg.SetDataDirs(config.GameBuild, set)
		res.DataDirs = set
	}
	if err != nil {
		return res, err
	}
	warn := func(format string, a ...any) {
		m := fmt.Sprintf(format, a...)
		res.Warnings = append(res.Warnings, m)
		logf("Warning: %s", m)
	}
	ids, _, err := selectedPackages(ctx, d, "build", selected, warn)
	if err != nil {
		return nil, err
	}
	home := fsutil.Home()
	newPkgs := map[string]state.BuildPackage{}
	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}
		pkg, err := d.Client.Package(ctx, id)
		if err != nil {
			warn("package %s: %v", id, err)
			res.Skipped++
			continue
		}
		if bmm.GameFamily(pkg.Family) != bmm.FamilyBuild {
			continue
		}
		releaseID, err := latestRelease(d, pkg)
		if err != nil {
			warn("%v", err)
			res.Skipped++
			continue
		}
		// Same release, ZIPs present: trusted, unless the files are to be checked (VerifyFiles),
		// when the install below hashes each ZIP and downloads again what differs.
		if prior, ok := d.State.Build[id]; ok && !d.Cfg.VerifyFiles && prior.ReleaseID == releaseID && allExist(prior.Groups) {
			prior.Title, prior.Port = pkg.Title, pkg.PreferredPort
			newPkgs[id] = prior
			res.Synced++
			continue
		}
		m, err := d.Client.Manifest(ctx, releaseID)
		if err != nil {
			warn("%s: %v", pkg.Title, err)
			res.Skipped++
			continue
		}
		bp, err := installBuild(ctx, d, home, pkg, m)
		if err != nil {
			warn("%s: %v", pkg.Title, err)
			res.Skipped++
			if prior, ok := d.State.Build[id]; ok {
				newPkgs[id] = prior // keep what worked before
			}
			continue
		}
		logf("%s: ready (%s)", pkg.Title, build.GameBySlug(bp.BaseGame).Title)
		newPkgs[id] = bp
		res.Synced++
	}
	if ctx.Err() != nil {
		for id, p := range d.State.Build {
			if _, ok := newPkgs[id]; !ok {
				newPkgs[id] = p
			}
		}
		d.State.Build = newPkgs
		d.State.Save()
		return res, ctx.Err()
	}
	if d.DeleteFiles {
		used := map[string]bool{}
		for _, p := range newPkgs {
			for _, dir := range p.Dirs {
				used[dir] = true
			}
		}
		for _, p := range d.State.Packages {
			for _, dir := range p.Dirs {
				used[dir] = true
			}
		}
		for _, p := range d.State.Quake {
			for _, dir := range p.Dirs {
				used[dir] = true
			}
		}
		for id, p := range d.State.Build {
			if _, kept := newPkgs[id]; kept {
				continue
			}
			for _, dir := range p.Dirs {
				if !used[dir] && filepath.Dir(filepath.Dir(dir)) == filepath.Clean(d.Cfg.LibraryDir) {
					os.RemoveAll(dir)
				}
			}
			logf("%s: removed", p.Title)
		}
	}
	d.State.SetSelected("build", selected)
	d.State.Build = newPkgs
	if err := d.State.Save(); err != nil {
		return res, err
	}
	return res, nil
}

func installBuild(ctx context.Context, d Deps, home string, pkg *bmm.Package, m *bmm.Manifest) (state.BuildPackage, error) {
	if bmm.GameFamily(m.Family) != bmm.FamilyBuild {
		return state.BuildPackage{}, errors.New("the release is not a Build engine release")
	}
	if len(m.LoadOrder) == 0 {
		return state.BuildPackage{}, errors.New("the release has no files")
	}
	slug, trusted := "duke3d", []string(nil)
	if m.Iwad != nil {
		slug, trusted = m.Iwad.GameID, m.Iwad.TrustedSha256
	}
	g := build.GameBySlug(slug)
	if g == nil {
		return state.BuildPackage{}, fmt.Errorf("base game %q is not one this fps-bridge knows; update it", slug)
	}
	if len(build.FindData(g, d.Cfg.For("build").DataDirs[g.Slug], home, trusted)) == 0 {
		return state.BuildPackage{}, fmt.Errorf("needs %s, but no %s was found (set its folder in Settings, or store its files on the server's game page if the game is free)", g.Title, g.File)
	}
	bp := state.BuildPackage{Title: pkg.Title, ReleaseID: m.RootReleaseID, BaseGame: g.Slug, Port: pkg.PreferredPort}
	seen := map[string]bool{}
	for _, e := range m.LoadOrder {
		dir := filepath.Join(d.Cfg.LibraryDir, "releases", fsutil.SafeName(e.ReleaseID))
		p, err := fetch.Ensure(ctx, d.Client, fetch.File{FileID: e.FileID, Name: e.Name, Size: e.Size, Sha256: e.Sha256}, dir, d.Progress)
		if err != nil {
			return state.BuildPackage{}, err
		}
		bp.Groups = append(bp.Groups, p)
		if !seen[dir] {
			seen[dir] = true
			bp.Dirs = append(bp.Dirs, dir)
		}
	}
	// The root release's own ZIP (the last entry) says what to start.
	c, err := build.Inspect(bp.Groups[len(bp.Groups)-1])
	if err != nil {
		return state.BuildPackage{}, err
	}
	bp.Maps, bp.Con, bp.Def = c.Maps, c.Con, c.Def
	if m.Layout != nil && m.Layout.StartMap != "" {
		for _, mp := range c.Maps {
			if strings.EqualFold(mp, m.Layout.StartMap) {
				bp.StartMap = mp // the server's choice, as the ZIP spells it
			}
		}
	}
	return bp, nil
}

func allExist(files []string) bool {
	for _, f := range files {
		if !fsutil.Exists(f) {
			return false
		}
	}
	return len(files) > 0
}
