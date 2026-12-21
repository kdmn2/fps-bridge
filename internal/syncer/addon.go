package syncer

// Add-ons: a package of maps made for a mod (a map for Arcane Dimensions) whose only dependency
// is that mod is installed into the mod's folder, beside its files, rather than into a folder of
// its own holding a copy of the mod (internal/quakeinstall, addon.go). The mod is installed as a
// package of its own, pulled in when it is not chosen itself.

import (
	"context"
	"errors"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"fps-bridge/internal/fetch"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/quakeinstall"
	"fps-bridge/internal/state"
)

// errBaseNotInstalled reports an add-on whose mod could not be installed this sync.
var errBaseNotInstalled = errors.New("the mod it needs is not installed")

type addonPlan struct {
	baseReleaseID string
	basePackageID string
	baseGamedir   string
	files         []string // maps/<file>, as the add-on installs them
	srcs          []quakeinstall.Source
	dirs          []string // download cache folders of its own files
}

// findAddon reports whether pl is an add-on: exactly one other release in its load order, a mod
// with a folder of its own and no dependency of its own, and files of pl's own that are maps
// only. Its own files are downloaded here to look at them. nil = install it the usual way.
func findAddon(ctx context.Context, d Deps, pl *quakePlan) *addonPlan {
	m := pl.manifest
	var own, deps []int
	other := ""
	for i, e := range m.LoadOrder {
		switch {
		case e.ReleaseID == m.RootReleaseID:
			own = append(own, i)
		case other == "" || other == e.ReleaseID:
			other = e.ReleaseID
			deps = append(deps, i)
		default:
			return nil // more than one dependency
		}
	}
	if other == "" || len(own) == 0 {
		return nil
	}
	bm, err := d.Client.Manifest(ctx, other)
	if err != nil {
		return nil
	}
	bgd := bm.GameDir()
	if bgd == nil || bgd.Gamedir == "" || strings.EqualFold(bgd.Gamedir, pl.gamedir.Gamedir) || len(bm.LoadOrder) != len(deps) {
		return nil
	}
	for _, e := range bm.LoadOrder {
		if e.ReleaseID != other {
			return nil // the mod has a dependency of its own
		}
	}
	rel, err := d.Client.Release(ctx, other)
	if err != nil || rel.PackageID == "" {
		return nil // a server that does not say whose release it is
	}
	a := &addonPlan{baseReleaseID: other, basePackageID: rel.PackageID, baseGamedir: bgd.Gamedir}
	seen := map[string]bool{}
	for _, i := range own {
		e := m.LoadOrder[i]
		dir := filepath.Join(d.Cfg.LibraryDir, "releases", fsutil.SafeName(e.ReleaseID))
		p, err := fetch.Ensure(ctx, d.Client, fetch.File{FileID: e.FileID, Name: e.Name, Size: e.Size, Sha256: e.Sha256}, dir, nil) // before the sync's total is known: not counted
		if err != nil {
			return nil // the usual install reports it
		}
		root := ""
		if e.ArchiveRoot != nil {
			root = *e.ArchiveRoot
		}
		a.srcs = append(a.srcs, quakeinstall.Source{Zip: p, Name: e.Name, Root: root, InstallDir: e.InstallDir})
		if !seen[dir] {
			seen[dir] = true
			a.dirs = append(a.dirs, dir)
		}
	}
	if a.files, err = quakeinstall.AddonFiles(a.srcs); err != nil {
		return nil
	}
	return a
}

// pullInBases makes sure each add-on's mod is planned at the release the add-on needs. A chosen
// mod at another release, or one that cannot be planned, sends the add-on into a folder of its
// own. It returns the ids of the mods pulled in (not chosen themselves), in order.
func pullInBases(ctx context.Context, d Deps, game string, bases *quake.BaseGames, plans map[string]*quakePlan, gamedirOwner map[string]string) []string {
	var ids []string
	for _, id := range sortedKeys(plans) {
		if plans[id] != nil && plans[id].addon != nil {
			ids = append(ids, id)
		}
	}
	var pulled []string
	for _, id := range ids {
		pl := plans[id]
		a := pl.addon
		base, chosen := plans[a.basePackageID]
		switch {
		case chosen && base == nil:
			pl.addon = nil
		case chosen && base.addon != nil:
			pl.addon = nil // a chain of add-ons: keep it simple
		case chosen && base.manifest.RootReleaseID != a.baseReleaseID:
			d.logf("%s needs %s at another release than the one chosen; it gets a folder of its own", pl.pkg.Title, base.pkg.Title)
			pl.addon = nil
		case chosen:
			if len(base.pulledBy) > 0 {
				base.pulledBy = append(base.pulledBy, pl.pkg.Title)
			}
		default:
			bp, err := resolveQuakeAt(ctx, d, game, bases, a.basePackageID, a.baseReleaseID)
			if err != nil || !strings.EqualFold(bp.gamedir.Gamedir, a.baseGamedir) {
				pl.addon = nil
				continue
			}
			if other, clash := gamedirOwner[strings.ToLower(a.baseGamedir)]; clash {
				d.logf("%s: the folder %s of the mod it needs is used by %s; it gets a folder of its own", pl.pkg.Title, a.baseGamedir, other)
				pl.addon = nil
				continue
			}
			gamedirOwner[strings.ToLower(a.baseGamedir)] = bp.pkg.Title
			bp.pulledBy = []string{pl.pkg.Title}
			plans[a.basePackageID] = bp
			pulled = append(pulled, a.basePackageID)
		}
		if pl.addon == nil {
			// It now needs a folder of its own, which may clash like any other.
			g := strings.ToLower(pl.gamedir.Gamedir)
			if other, clash := gamedirOwner[g]; clash {
				d.logf("%s: gamedir %s is already used by %s, skipped", pl.pkg.Title, pl.gamedir.Gamedir, other)
				delete(plans, id)
				continue
			}
			gamedirOwner[g] = pl.pkg.Title
		}
	}
	return pulled
}

func sortedKeys(m map[string]*quakePlan) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// installAddon installs pl's maps into its mod's folder.
func installAddon(ctx context.Context, d Deps, game, basedir string, pl *quakePlan) (state.QuakePackage, error) {
	a := pl.addon
	if owner, ok, err := quakeinstall.Owner(basedir, a.baseGamedir); err != nil || !ok || owner != a.basePackageID {
		return state.QuakePackage{}, errBaseNotInstalled
	}
	files, err := quakeinstall.InstallAddon(basedir, a.baseGamedir, a.srcs, quakeinstall.AddonOptions{
		PackageID: pl.pkg.PackageID, ReleaseID: pl.manifest.RootReleaseID, BasePackageID: a.basePackageID})
	if err != nil {
		return state.QuakePackage{}, err
	}
	g := game
	if g == "quake" {
		g = ""
	}
	return state.QuakePackage{
		Game: g, Title: pl.pkg.Title, ReleaseID: pl.manifest.RootReleaseID, BaseDir: basedir, Gamedir: a.baseGamedir,
		BaseGame: pl.base.ID, StartMap: addonStartMap(pl.gamedir.StartMap, files), AddonOf: a.basePackageID,
		Files: files, Dirs: a.dirs,
	}, nil
}

// addonStartMap is the map Play starts: the one the server names, else the add-on's only map.
func addonStartMap(named string, files []string) string {
	if named != "" {
		return named
	}
	only := ""
	for _, f := range files {
		if strings.EqualFold(path.Ext(f), ".bsp") {
			if only != "" {
				return "" // several maps: the mod's menu
			}
			only = strings.TrimSuffix(path.Base(f), path.Ext(f))
		}
	}
	return only
}

// addonUpToDate reports whether prior already is pl's add-on install, with its marker and files.
func addonUpToDate(prior state.QuakePackage, basedir string, pl *quakePlan) bool {
	a := pl.addon
	if a == nil || prior.AddonOf != a.basePackageID || prior.ReleaseID != pl.manifest.RootReleaseID ||
		prior.BaseDir != basedir || prior.Gamedir != a.baseGamedir || prior.BaseGame != pl.base.ID || len(prior.Files) == 0 {
		return false
	}
	if _, rel, ok := quakeinstall.AddonInstalled(basedir, a.baseGamedir, pl.pkg.PackageID); !ok || rel != prior.ReleaseID {
		return false
	}
	for _, f := range prior.Files {
		if !fsutil.Exists(filepath.Join(basedir, a.baseGamedir, filepath.FromSlash(f))) {
			return false
		}
	}
	return true
}

// addonStaysApart reports whether an add-on installed in a folder of its own must stay there:
// its maps would clash with files in its mod's folder.
func addonStaysApart(basedir string, pl *quakePlan) bool {
	a := pl.addon
	if quakeinstall.AddonClashes(basedir, a.baseGamedir, pl.pkg.PackageID, a.files) {
		pl.addon = nil
		return true
	}
	return false
}
