package syncer

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/fetch"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/quakeinstall"
	"fps-bridge/internal/state"
)

type quakePlan struct {
	pkg      *bmm.Package
	manifest *bmm.Manifest
	gamedir  *bmm.QuakeInfo
	base     quake.BaseGame
	addon    *addonPlan // maps going into the folder of the mod they need; nil = a folder of its own
	pulledBy []string   // titles of the add-ons that need this package (not chosen itself)
}

// SyncQuake installs the selected collections' Quake packages, each as a gamedir of the Quake
// base folder, where Quake ports and couch-quake find them. Doom packages are left to Sync.
func SyncQuake(ctx context.Context, d Deps, selected []string) (*Result, error) {
	return SyncGameDir(ctx, d, "quake", selected)
}

// SyncGameDir installs the selected collections' packages of one gamedir game (quake, quake2,
// halflife), each as a gamedir of that game's base folder. Other games' packages, and other
// games' installs, are left alone.
func SyncGameDir(ctx context.Context, d Deps, game string, selected []string) (*Result, error) {
	if d.Cfg.ServerURL == "" || d.Cfg.Token == "" {
		return nil, errors.New("server URL and token are not set")
	}
	spec := quake.SpecFor(game)
	if spec == nil {
		return nil, fmt.Errorf("%s is not a game installed into a mod folder", game)
	}
	// Base game files the server offers come first, so a device without the game can use them.
	d.swaps = &baseSwaps{answered: map[string]bool{}}
	basedir, err := ensureBaseFiles(ctx, d, game)
	if err != nil {
		return nil, err
	}
	newBaseDir := ""
	if basedir != d.Cfg.For(game).BaseDir {
		newBaseDir = basedir
		d.Cfg.Settings(game).BaseDir = basedir
	}
	if basedir == "" {
		return nil, fmt.Errorf("the %s base folder is not set (Settings, in %s mode)", spec.Title, spec.Title)
	}
	if !spec.IsBaseDir(basedir) {
		return nil, fmt.Errorf("%s is not a %s base folder: it has no %s/%s", basedir, spec.Title, spec.BaseFolder, spec.IdentFile)
	}
	// Work on this game's installs only; the others are put back unchanged at the end.
	mine, others := map[string]state.QuakePackage{}, map[string]state.QuakePackage{}
	for id, p := range d.State.Quake {
		if p.GameOf() == game {
			mine[id] = p
		} else {
			others[id] = p
		}
	}
	merge := func(m map[string]state.QuakePackage) map[string]state.QuakePackage {
		for id, p := range others {
			m[id] = p
		}
		return m
	}
	res := &Result{BaseDir: newBaseDir}
	warn := func(format string, a ...any) {
		msg := fmt.Sprintf(format, a...)
		res.Warnings = append(res.Warnings, msg)
		d.logf("Warning: %s", msg)
	}
	pkgIDs, _, err := selectedPackages(ctx, d, game, selected, warn)
	if err != nil {
		return nil, err
	}

	// Phase 1: metadata, base games, and gamedirs that would clash.
	bases := &quake.BaseGames{BaseDir: basedir, Spec: spec}
	plans := map[string]*quakePlan{}
	var quakeIDs []string
	gamedirOwner := map[string]string{} // lower-case gamedir -> package title
	var total int64
	counted := map[string]bool{}
	for _, id := range pkgIDs {
		pl, err := resolveQuake(ctx, d, game, bases, id)
		if errors.Is(err, errOtherFamily) {
			continue
		}
		quakeIDs = append(quakeIDs, id)
		if err != nil {
			warn("%v", err)
			continue
		}
		pl.addon = findAddon(ctx, d, pl)
		if pl.addon == nil {
			g := strings.ToLower(pl.gamedir.Gamedir)
			if other, clash := gamedirOwner[g]; clash {
				warn("%s: gamedir %s is already used by %s, skipped", pl.pkg.Title, pl.gamedir.Gamedir, other)
				continue
			}
			gamedirOwner[g] = pl.pkg.Title
		}
		plans[id] = pl
	}
	// Add-ons need their mod installed at the release they were made for: a chosen mod at
	// another release sends the add-on into a folder of its own; a mod not chosen is pulled in.
	pulled := pullInBases(ctx, d, game, bases, plans, gamedirOwner)
	var first, later []string // mods (and what failed) first, then the add-ons that go into them
	for _, id := range quakeIDs {
		if pl := plans[id]; pl != nil && pl.addon != nil {
			later = append(later, id)
		} else {
			first = append(first, id)
		}
	}
	quakeIDs = append(append(first, pulled...), later...)
	for _, id := range quakeIDs {
		pl := plans[id]
		if pl == nil {
			continue
		}
		if pl.addon != nil {
			continue // its own files were downloaded while planning; the mod's come with the mod
		}
		for _, e := range pl.manifest.LoadOrder {
			if !counted[e.FileID] {
				counted[e.FileID] = true
				total += e.Size
			}
		}
	}
	if d.Total != nil {
		d.Total(total + d.swaps.bytes)
	}

	// Phase 2: download and install.
	newPkgs := map[string]state.QuakePackage{}
	for _, id := range quakeIDs {
		prior, hadPrior := mine[id]
		pl := plans[id]
		if pl == nil {
			if hadPrior {
				newPkgs[id] = prior // transient failure: keep what worked before
			}
			res.Skipped++
			continue
		}
		// With VerifyFiles the mod is installed again from its hash-checked ZIPs, which replaces
		// every file the bridge put there and keeps the player's own.
		if hadPrior && !d.Cfg.VerifyFiles && ((prior.AddonOf == "" && quakeUpToDate(prior, basedir, pl) && (pl.addon == nil || addonStaysApart(basedir, pl))) || addonUpToDate(prior, basedir, pl)) {
			// Same release in the same place, nothing deleted: unpacking a big mod
			// again on every sync would only cost time.
			// Renaming a package or choosing its port does not make a new release.
			prior.Title, prior.Port = pl.pkg.Title, pl.pkg.PreferredPort
			newPkgs[id] = prior
			res.Synced++
			d.logf("%s: up to date", pl.pkg.Title)
			continue
		}
		if len(pl.pulledBy) > 0 {
			d.logf("Syncing %s (needed by %s)", pl.pkg.Title, strings.Join(pl.pulledBy, ", "))
		} else {
			d.logf("Syncing %s", pl.pkg.Title)
		}
		var qp state.QuakePackage
		var err error
		if pl.addon != nil {
			qp, err = installAddon(ctx, d, game, basedir, pl)
			if errors.Is(err, quakeinstall.ErrAddonClash) || errors.Is(err, errBaseNotInstalled) {
				d.logf("%s: %v; it gets a folder of its own", pl.pkg.Title, err)
				pl.addon = nil
				qp, err = installQuake(ctx, d, game, basedir, pl)
			}
		} else {
			qp, err = installQuake(ctx, d, game, basedir, pl)
		}
		if err != nil {
			warn("%s: %v", pl.pkg.Title, err)
			if hadPrior {
				newPkgs[id] = prior
			}
			res.Skipped++
			continue
		}
		qp.Port = pl.pkg.PreferredPort
		if hadPrior && (prior.BaseDir != qp.BaseDir || prior.Gamedir != qp.Gamedir || prior.AddonOf != qp.AddonOf) {
			removeQuakeInstall(d, id, prior, warn)
		}
		newPkgs[id] = qp
		res.Synced++
		if qp.AddonOf != "" {
			d.logf("%s: installed %d map file(s) into %s, beside the mod it needs", pl.pkg.Title, len(qp.Files), filepath.Join(basedir, qp.Gamedir))
		} else {
			d.logf("%s: installed %d file(s) into %s", pl.pkg.Title, len(qp.Files), filepath.Join(basedir, qp.Gamedir))
		}
		if ctx.Err() != nil {
			break
		}
	}
	if ctx.Err() != nil {
		for id, p := range mine {
			if _, ok := newPkgs[id]; !ok {
				newPkgs[id] = p
			}
		}
		d.State.Quake = merge(newPkgs)
		d.State.Save()
		return res, ctx.Err()
	}

	// Phase 3: packages no longer selected.
	var gone []string
	for id := range mine {
		if _, ok := newPkgs[id]; !ok {
			gone = append(gone, id)
		}
	}
	// Add-ons first, so a mod leaves its folder only after the maps installed into it.
	sort.Slice(gone, func(i, j int) bool {
		ai, aj := mine[gone[i]].AddonOf != "", mine[gone[j]].AddonOf != ""
		if ai != aj {
			return ai
		}
		return gone[i] < gone[j]
	})
	for _, id := range gone {
		p := mine[id]
		if !d.DeleteFiles {
			newPkgs[id] = p // still on disk: remembered so a later sync can remove it
			d.logf("%s is no longer selected; its gamedir %s stays (tick \"also delete\" to remove it)", p.Title, p.Gamedir)
			continue
		}
		removeQuakeInstall(d, id, p, warn)
	}
	if d.DeleteFiles {
		used := map[string]bool{}
		for _, p := range newPkgs {
			for _, dir := range p.Dirs {
				used[dir] = true
			}
		}
		for _, p := range others {
			for _, dir := range p.Dirs {
				used[dir] = true
			}
		}
		for _, p := range d.State.Packages {
			for _, dir := range p.Dirs {
				used[dir] = true
			}
		}
		for _, p := range mine {
			for _, dir := range p.Dirs {
				if !used[dir] && strings.HasPrefix(dir, d.Cfg.LibraryDir+string(filepath.Separator)) {
					used[dir] = true
					removeDir(dir)
					d.logf("Removed %s", dir)
				}
			}
		}
	}

	d.State.SetSelected(game, selected)
	d.State.Quake = merge(newPkgs)
	if err := d.State.Save(); err != nil {
		return res, fmt.Errorf("saving state: %w", err)
	}
	return res, nil
}

func removeQuakeInstall(d Deps, id string, p state.QuakePackage, warn func(string, ...any)) {
	if p.BaseDir == "" || p.Gamedir == "" {
		return
	}
	if p.AddonOf != "" {
		if err := quakeinstall.RemoveAddon(p.BaseDir, p.Gamedir, id); err != nil {
			warn("%s: not removed: %v", p.Title, err)
			return
		}
		d.logf("Removed %s from %s", p.Title, filepath.Join(p.BaseDir, p.Gamedir))
		return
	}
	kept, err := quakeinstall.Remove(p.BaseDir, p.Gamedir, id)
	switch {
	case err != nil:
		warn("%s: not removed: %v", p.Title, err)
	case len(kept) > 0:
		d.logf("Removed %s from %s; kept %d file(s) the game wrote there (saves, config)", p.Title, filepath.Join(p.BaseDir, p.Gamedir), len(kept))
	default:
		d.logf("Removed %s", filepath.Join(p.BaseDir, p.Gamedir))
	}
}

func resolveQuake(ctx context.Context, d Deps, game string, bases *quake.BaseGames, packageID string) (*quakePlan, error) {
	return resolveQuakeAt(ctx, d, game, bases, packageID, "")
}

// resolveQuakeAt is resolveQuake for an exact release ("" = the package's latest).
func resolveQuakeAt(ctx context.Context, d Deps, game string, bases *quake.BaseGames, packageID, releaseID string) (*quakePlan, error) {
	pkg, err := d.Client.Package(ctx, packageID)
	if err != nil {
		return nil, fmt.Errorf("package %s: %w", packageID, err)
	}
	if bmm.GameFamily(pkg.Family) != game {
		return nil, errOtherFamily
	}
	if releaseID == "" {
		if releaseID, err = latestRelease(d, pkg); err != nil {
			return nil, err
		}
	}
	m, err := d.Client.Manifest(ctx, releaseID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pkg.Title, err)
	}
	gd := m.GameDir()
	if bmm.GameFamily(m.Family) != game || gd == nil {
		return nil, fmt.Errorf("%s: the server sent no mod folder for release %s, skipped", pkg.Title, releaseID)
	}
	if len(m.LoadOrder) == 0 {
		return nil, fmt.Errorf("%s: release has no files, skipped", pkg.Title)
	}
	pl := &quakePlan{pkg: pkg, manifest: m, gamedir: gd}
	id, title, folder, ident, trusted := bases.Spec.ID, bases.Spec.Title, "", "", []string(nil)
	if m.Iwad != nil {
		id, title, folder, ident, trusted = m.Iwad.GameID, m.Iwad.Title, m.Iwad.BaseDir, m.Iwad.IdentFile, m.Iwad.TrustedSha256
	}
	pl.base, err = bases.FindIn(id, title, folder, ident, trusted)
	var wrong *quake.WrongVersion
	if errors.As(err, &wrong) {
		if err = swapBase(ctx, d, game, id, pkg.Title, wrong, trusted); err == nil {
			bases.Rescan()
			pl.base, err = bases.FindIn(id, title, folder, ident, trusted)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%s %v", pkg.Title, err)
	}
	if err := quakeinstall.ValidGamedir(gd.Gamedir, append(bases.Spec.Reserved(), pl.base.Folder)...); err != nil {
		return nil, fmt.Errorf("%s: %v", pkg.Title, err)
	}
	return pl, nil
}

func installQuake(ctx context.Context, d Deps, game, basedir string, pl *quakePlan) (state.QuakePackage, error) {
	m, gd := pl.manifest, pl.gamedir
	var srcs []quakeinstall.Source
	var dirs []string
	seen := map[string]bool{}
	for _, e := range m.LoadOrder {
		dir := filepath.Join(d.Cfg.LibraryDir, "releases", fsutil.SafeName(e.ReleaseID))
		p, err := fetch.Ensure(ctx, d.Client, fetch.File{FileID: e.FileID, Name: e.Name, Size: e.Size, Sha256: e.Sha256}, dir, d.Progress)
		if err != nil {
			return state.QuakePackage{}, err
		}
		root := ""
		if e.ArchiveRoot != nil {
			root = *e.ArchiveRoot
		}
		srcs = append(srcs, quakeinstall.Source{Zip: p, Name: e.Name, Root: root, InstallDir: e.InstallDir})
		if !seen[dir] {
			seen[dir] = true
			dirs = append(dirs, dir)
		}
	}
	files, err := quakeinstall.Install(basedir, gd.Gamedir, srcs, quakeinstall.Options{
		PackageID: pl.pkg.PackageID, ReleaseID: m.RootReleaseID,
		Reserved: append(quake.SpecFor(game).Reserved(), pl.base.Folder),
	})
	if err != nil {
		return state.QuakePackage{}, err
	}
	g := game
	if g == "quake" {
		g = "" // as written before the other games, so older bridges read it the same
	}
	return state.QuakePackage{
		Game: g, Title: pl.pkg.Title, ReleaseID: m.RootReleaseID, BaseDir: basedir, Gamedir: gd.Gamedir,
		BaseGame: pl.base.ID, StartMap: gd.StartMap, Files: files, Dirs: dirs,
	}, nil
}

// quakeUpToDate reports whether prior already is pl's release, installed in
// the same base folder and gamedir for the same base game, with its marker and
// every file it installed still there.
func quakeUpToDate(prior state.QuakePackage, basedir string, pl *quakePlan) bool {
	if prior.ReleaseID != pl.manifest.RootReleaseID || prior.BaseDir != basedir ||
		prior.Gamedir != pl.gamedir.Gamedir || prior.BaseGame != pl.base.ID ||
		prior.StartMap != pl.gamedir.StartMap || len(prior.Files) == 0 {
		return false
	}
	dir := filepath.Join(basedir, prior.Gamedir)
	if !fsutil.Exists(filepath.Join(dir, quakeinstall.Marker)) {
		return false
	}
	for _, f := range prior.Files {
		if quakeinstall.EngineName(f) != f {
			return false // installed by an older bridge under a name the engine does not find
		}
		if !fsutil.Exists(filepath.Join(dir, filepath.FromSlash(f))) {
			return false
		}
	}
	return true
}

// ForGame returns the sync of a game mode, nil for a game this bridge cannot sync yet.
func ForGame(game string) func(context.Context, Deps, []string) (*Result, error) {
	switch game {
	case "", "doom":
		return Sync
	case "build":
		return SyncBuild
	case "quake", "quake2", "halflife":
		return func(ctx context.Context, d Deps, sel []string) (*Result, error) {
			return SyncGameDir(ctx, d, game, sel)
		}
	}
	return nil
}
