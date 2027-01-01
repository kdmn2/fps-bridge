// Package syncer turns selected collections into downloaded and installed maps, ready to play.
package syncer

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/config"
	"fps-bridge/internal/fetch"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/runner"
	"fps-bridge/internal/state"
	"fps-bridge/internal/unpack"
)

// Deps are the pieces a sync needs; tests replace the function fields.
type Deps struct {
	Cfg         *config.Config
	Client      *bmm.Client
	State       *state.State
	Log         func(string)
	Progress    func(delta int64) // bytes downloaded since the last call
	Total       func(total int64) // total bytes the sync will fetch at most
	DeleteFiles bool              // remove library files of packages no longer wanted
	// AskBase (optional) asks the player whether the server's copy of a base game file may take the
	// place of theirs, which no map accepts. Without it the answer is no.
	AskBase func(context.Context, BaseQuestion) bool

	swaps *baseSwaps // what was asked during this sync
}

type Result struct {
	Synced   int
	Skipped  int
	Warnings []string
	// BaseDir is a base folder the sync started using for its game (base game files were
	// downloaded into it, or a detected install was used): the caller saves it in the settings.
	BaseDir string
	// DataDirs are Build data folders, by base game slug, the sync started using (base game
	// files were downloaded into them): the caller saves them in the Build settings.
	DataDirs map[string]string
}

type plan struct {
	pkg      *bmm.Package
	manifest *bmm.Manifest
	iwadPath string
	iwadFile *iwadFile // to download when iwadPath is empty
}

func (d *Deps) logf(format string, a ...any) {
	if d.Log != nil {
		d.Log(fmt.Sprintf(format, a...))
	}
}

// Sync makes the Doom maps on this device match the selected collections.
func Sync(ctx context.Context, d Deps, selected []string) (*Result, error) {
	if d.Cfg.ServerURL == "" || d.Cfg.Token == "" {
		return nil, errors.New("server URL and token are not set")
	}
	if d.Client.OnWait == nil {
		d.Client.OnWait = func(m string) { d.logf("%s", m) }
	}
	res := &Result{}
	warn := func(format string, a ...any) {
		msg := fmt.Sprintf(format, a...)
		res.Warnings = append(res.Warnings, msg)
		d.logf("Warning: %s", msg)
	}
	pkgIDs, err := selectedPackages(ctx, d, "doom", selected, warn)
	if err != nil {
		return nil, err
	}

	iwads := newIwadIndex(d)

	// Phase 1: resolve everything that needs only metadata.
	plans := map[string]*plan{}
	var total int64
	counted := map[string]bool{}
	doomIDs := pkgIDs[:0:0]
	for _, id := range pkgIDs {
		pl, err := resolve(ctx, d, iwads, id)
		if errors.Is(err, errOtherFamily) {
			continue // a Quake package: Quake mode installs it
		}
		doomIDs = append(doomIDs, id)
		if err != nil {
			warn("%v", err)
			continue
		}
		plans[id] = pl
		if f := pl.iwadFile; f != nil && !counted[f.FileID] {
			counted[f.FileID] = true
			total += f.Size
		}
		for _, e := range pl.manifest.LoadOrder {
			if !counted[e.FileID] {
				counted[e.FileID] = true
				total += e.Size
			}
		}
	}
	games := iwads.chosen(ctx, selected)
	for _, slug := range games {
		for _, f := range iwads.lacking(ctx, slug) {
			if !counted[f.FileID] {
				counted[f.FileID] = true
				total += f.Size
			}
		}
	}
	if d.Total != nil {
		d.Total(total)
	}
	pkgIDs = doomIDs

	// Phase 2: download.
	newPkgs := map[string]state.Package{}
	for _, id := range pkgIDs {
		prior, hadPrior := d.State.Packages[id]
		pl := plans[id]
		if pl == nil {
			if hadPrior { // transient failure: keep what worked before
				newPkgs[id] = prior
			}
			res.Skipped++
			continue
		}
		d.logf("Syncing %s", pl.pkg.Title)
		sp, err := install(ctx, d, iwads, pl)
		if err != nil {
			warn("%s: %v", pl.pkg.Title, err)
			if hadPrior {
				newPkgs[id] = prior
			}
			res.Skipped++
			continue
		}
		newPkgs[id] = sp
		res.Synced++
	}
	newGames := map[string]state.DoomGame{}
	for _, slug := range games {
		g, err := iwads.game(ctx, slug)
		if err != nil {
			warn("%v", err)
			res.Skipped++
			if prior, ok := d.State.DoomGames[slug]; ok { // keep what worked before
				newGames[slug] = prior
			}
			continue
		}
		newGames[slug] = g
		res.Synced++
	}
	if ctx.Err() != nil {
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
				if !used[dir] && strings.HasPrefix(dir, d.Cfg.LibraryDir+string(filepath.Separator)) {
					removeDir(dir)
					d.logf("Removed %s", dir)
				}
			}
		}
	}

	d.State.Selected = selected
	d.State.Packages = newPkgs
	d.State.DoomGames = newGames
	if err := d.State.Save(); err != nil {
		return res, fmt.Errorf("saving state: %w", err)
	}
	return res, nil
}

func resolve(ctx context.Context, d Deps, iwads *iwadIndex, packageID string) (*plan, error) {
	pkg, err := d.Client.Package(ctx, packageID)
	if err != nil {
		return nil, fmt.Errorf("package %s: %w", packageID, err)
	}
	if f := bmm.GameFamily(pkg.Family); f != bmm.FamilyDoom {
		if f == "" {
			return nil, fmt.Errorf("%s is a %s package, which this fps-bridge does not know; update it", pkg.Title, pkg.Family)
		}
		return nil, errOtherFamily
	}
	releaseID, err := latestRelease(d, pkg)
	if err != nil {
		return nil, err
	}
	m, err := d.Client.Manifest(ctx, releaseID)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", pkg.Title, err)
	}
	if bmm.GameFamily(m.Family) != bmm.FamilyDoom {
		return nil, errOtherFamily
	}
	if len(m.LoadOrder) == 0 {
		return nil, fmt.Errorf("%s: release has no files, skipped", pkg.Title)
	}
	pl := &plan{pkg: pkg, manifest: m}
	switch {
	case m.Iwad == nil:
		// The release names no IWAD (the server has no game data for it). Use the configured
		// fallback, then DOOM2.WAD, which most maps target.
		pl.iwadPath = iwads.named(d.Cfg.DefaultIWAD)
		if pl.iwadPath == "" {
			pl.iwadPath = iwads.named("DOOM2.WAD")
			if pl.iwadPath != "" {
				d.logf("%s: release names no IWAD, assuming DOOM2.WAD", pkg.Title)
			}
		}
		if pl.iwadPath == "" {
			pl.iwadFile = iwads.offered(ctx, d.Cfg.DefaultIWAD)
		}
		if pl.iwadPath == "" && pl.iwadFile == nil {
			return nil, fmt.Errorf("%s: the server does not say which IWAD it needs, and there is no DOOM2.WAD here or on the server; set an IWAD in Settings", pkg.Title)
		}
	default:
		p, err := iwads.find(m.Iwad.TrustedSha256)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", pkg.Title, err)
		}
		if p == "" && len(m.Iwad.TrustedSha256) == 0 {
			p = iwads.named(m.Iwad.IdentFile)
		}
		pl.iwadPath = p
		if p == "" && m.Iwad.FileID != "" && !m.Iwad.Commercial {
			pl.iwadFile = &iwadFile{Title: m.Iwad.Title, GameID: m.Iwad.GameID,
				File: fetch.File{FileID: m.Iwad.FileID, Name: iwadName(m.Iwad), Size: m.Iwad.Size, Sha256: m.Iwad.Sha256}}
		} else if p == "" {
			name := m.Iwad.Title
			if m.Iwad.IdentFile != "" {
				name += " (" + m.Iwad.IdentFile + ")"
			}
			return nil, fmt.Errorf("%s needs %s, whose IWAD is neither in the IWAD folder nor on the server", pkg.Title, name)
		}
	}
	return pl, nil
}

// errOtherFamily marks a package of the other game, which this sync leaves alone.
var errOtherFamily = errors.New("package of another game")

// latestRelease picks the release a sync installs: the one marked latest, else the newest published.
func latestRelease(d Deps, pkg *bmm.Package) (string, error) {
	switch {
	case pkg.LatestReleaseID != nil && *pkg.LatestReleaseID != "":
		return *pkg.LatestReleaseID, nil
	case len(pkg.Releases) > 0:
		// The server never picks a "latest" itself; this client uses the newest published release.
		d.logf("%s: no release is marked latest, using the newest published one (%s)", pkg.Title, pkg.Releases[0].Version)
		return pkg.Releases[0].ReleaseID, nil
	}
	return "", fmt.Errorf("%s: no published release on the server (publish one in the admin page), skipped", pkg.Title)
}

// OtherCollection stands, in a choice, for every released package of the game that is in no
// collection on the server (the library shows them as "Other").
const OtherCollection = "other"

// OtherGroup is that group's name in the library.
const OtherGroup = "Other"

// IsPackageChoice reports whether an entry of a choice is a single package (server package ids
// start "pkg_") rather than a collection.
func IsPackageChoice(id string) bool { return strings.HasPrefix(id, "pkg_") }

// GamesCollection stands, in a choice, for every Doom-engine game the server has an IWAD of, to be
// played without a map; a single one is chosen by its GameChoice.
const GamesCollection = "games"

const gamePrefix = "game_"

// GameChoice is the entry of a choice for one game, by the server's slug; it is also its id in Play.
func GameChoice(slug string) string { return gamePrefix + slug }

// IsGameChoice reports whether an entry of a choice is a single game.
func IsGameChoice(id string) bool { return strings.HasPrefix(id, gamePrefix) }

// selectedPackages lists the package IDs of a choice of game, each once: of whole collections first,
// then those chosen on their own. A choice holds collection ids, package ids (IsPackageChoice) and
// OtherCollection.
func selectedPackages(ctx context.Context, d Deps, game string, selected []string, warn func(string, ...any)) ([]string, error) {
	if d.Client.OnWait == nil {
		d.Client.OnWait = func(m string) { d.logf("%s", m) }
	}
	d.logf("Reading collections from the server")
	cols, err := d.Client.Collections(ctx)
	if err != nil {
		return nil, err
	}
	byID := map[string]bmm.Collection{}
	inCol := map[string]bool{}
	for _, c := range cols {
		byID[c.CollectionID] = c
		for _, p := range c.PackageIDs {
			inCol[p] = true
		}
	}
	var pkgIDs []string
	add := func(p string) {
		if !slices.Contains(pkgIDs, p) {
			pkgIDs = append(pkgIDs, p)
		}
	}
	for _, id := range selected {
		if IsPackageChoice(id) || IsGameChoice(id) || id == GamesCollection {
			continue
		}
		if id == OtherCollection {
			rel, err := d.Client.ReleasedPackages(ctx, game)
			if err != nil {
				return nil, err
			}
			var loose []string
			for p := range rel {
				if !inCol[p] {
					loose = append(loose, p)
				}
			}
			sort.Slice(loose, func(i, j int) bool {
				a, b := strings.ToLower(rel[loose[i]].Title), strings.ToLower(rel[loose[j]].Title)
				if a != b {
					return a < b
				}
				return loose[i] < loose[j]
			})
			for _, p := range loose {
				add(p)
			}
			continue
		}
		c, ok := byID[id]
		if !ok {
			warn("collection %s no longer exists on the server", id)
			continue
		}
		for _, p := range c.PackageIDs {
			add(p)
		}
	}
	for _, id := range selected {
		if IsPackageChoice(id) {
			add(id)
		}
	}
	return pkgIDs, nil
}

// fetchEntry puts a file of a load order into its release's folder in the library, unless it is
// there, and returns both.
func fetchEntry(ctx context.Context, d Deps, e bmm.LoadEntry, progress func(int64)) (file, dir string, err error) {
	dir = filepath.Join(d.Cfg.LibraryDir, "releases", fsutil.SafeName(e.ReleaseID))
	file, err = fetch.Ensure(ctx, d.Client, fetch.File{FileID: e.FileID, Name: e.Name, Size: e.Size, Sha256: e.Sha256}, dir, progress)
	return file, dir, err
}

func install(ctx context.Context, d Deps, iwads *iwadIndex, pl *plan) (state.Package, error) {
	m := pl.manifest
	var paths []string
	dirs := map[string]bool{}
	var dirList []string
	for _, e := range m.LoadOrder {
		p, dir, err := fetchEntry(ctx, d, e, d.Progress)
		if err != nil {
			return state.Package{}, err
		}
		loads := []string{p}
		if strings.EqualFold(filepath.Ext(p), ".zip") {
			// A zip that only wraps WADs cannot be loaded by the engine as it is.
			files, skipped, wrapped, err := unpack.Wrapped(p, filepath.Join(dir, "unpacked"), d.Cfg.VerifyFiles)
			if err != nil {
				return state.Package{}, err
			}
			if wrapped {
				loads = files
				d.logf("Unpacked %s", e.Name)
				if len(skipped) > 0 {
					d.logf("Not loading optional files from %s: %s", e.Name, strings.Join(skipped, ", "))
				}
			}
		}
		paths = append(paths, loads...)
		if !dirs[dir] {
			dirs[dir] = true
			dirList = append(dirList, dir)
		}
	}
	iwad := pl.iwadPath
	if iwad == "" && pl.iwadFile != nil {
		p, err := iwads.download(ctx, *pl.iwadFile)
		if err != nil {
			return state.Package{}, fmt.Errorf("downloading the IWAD of %s: %w", pl.iwadFile.Title, err)
		}
		iwad = p
	}
	base := ""
	if m.Iwad != nil {
		var err error
		if base, err = iwads.original(ctx, m.Iwad.GameID, iwad); err != nil {
			return state.Package{}, err
		}
		if runner.GameOfIWAD(iwad).Engine == runner.EngineStrife {
			iwads.voices(ctx, m.Iwad.GameID, iwad)
		}
	}
	return state.Package{
		Title:     pl.pkg.Title,
		Port:      pl.pkg.PreferredPort,
		ReleaseID: m.RootReleaseID,
		IWAD:      iwad,
		Files:     paths,
		Dirs:      dirList,
		BaseIWAD:  base,
	}, nil
}

func isIWADName(n string) bool {
	switch strings.ToLower(filepath.Ext(n)) {
	case ".wad", ".pk3", ".ipk3":
		return true
	}
	return false
}

func iwadName(i *bmm.Iwad) string {
	if n := fsutil.SafeName(filepath.Base(i.IdentFile)); i.IdentFile != "" && isIWADName(n) {
		return n // ports tell the games apart by this name too
	}
	if i.GameID != "" {
		return fsutil.SafeName(i.GameID) + ".wad"
	}
	return "iwad.wad"
}
