// Package syncer turns selected collections into downloaded files plus DoomRunnerPlus presets.
package syncer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/config"
	"fps-bridge/internal/couchdoom"
	"fps-bridge/internal/fetch"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/portlaunch"
	"fps-bridge/internal/runner"
	"fps-bridge/internal/standalone"
	"fps-bridge/internal/state"
	"fps-bridge/internal/unpack"
)

// Deps are the pieces a sync needs; tests replace the function fields.
type Deps struct {
	Cfg    *config.Config
	Client *bmm.Client
	State  *state.State
	Log    func(string)
	// LocateCouchDoom (optional) reports where a couch-doom install and its state folder are, to
	// warn when descriptions go somewhere couch-doom does not read.
	LocateCouchDoom func() (exe, state string)
	Progress        func(delta int64) // bytes downloaded since the last call
	Total           func(total int64) // total bytes the sync will fetch at most
	DeleteFiles     bool              // remove library files of packages no longer wanted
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
	iwadFile *iwadFile    // to download when iwadPath is empty
	release  *bmm.Release // best effort; may be nil
}

func (d *Deps) logf(format string, a ...any) {
	if d.Log != nil {
		d.Log(fmt.Sprintf(format, a...))
	}
}

// Sync makes the Deck match the selected collections.
func Sync(ctx context.Context, d Deps, selected []string) (*Result, error) {
	if d.Cfg.ServerURL == "" || d.Cfg.Token == "" {
		return nil, errors.New("server URL and token are not set")
	}
	doc, err := standalone.Open(*d.Cfg)
	if err != nil {
		return nil, err
	}
	engine, err := doc.PickEngine(d.Cfg.Engine)
	if err != nil && d.Cfg.Engine != "" {
		d.logf("The chosen port %s is not on this device; presets for couch-doom use another one", d.Cfg.Engine)
		engine, err = doc.PickEngine("")
	}
	if err != nil {
		return nil, err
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
	pkgIDs, groupOf, err := selectedPackages(ctx, d, "doom", selected, warn)
	if err != nil {
		return nil, err
	}

	iwads := newIwadIndex(d, doc)

	// Display names for categories, tags, games and ports; only used to enrich descriptions.
	tax, err := d.Client.Taxonomy(ctx)
	if err != nil {
		d.logf("Taxonomy unavailable (%v); descriptions will be plainer", err)
		tax = &bmm.Taxonomy{}
	}

	// Phase 1: resolve everything that needs only metadata.
	plans := map[string]*plan{}
	var total int64
	counted := map[string]bool{}
	doomIDs := pkgIDs[:0:0]
	for _, id := range pkgIDs {
		pl, err := resolve(ctx, d, doc, iwads, id)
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

	// Phase 2: download and build presets.
	newPkgs := map[string]state.Package{}
	presetOf := map[string]map[string]any{}
	names := map[string]bool{}
	for _, id := range pkgIDs {
		prior, hadPrior := d.State.Packages[id]
		pl := plans[id]
		if pl == nil {
			if hadPrior { // transient failure: keep what worked before
				newPkgs[id] = prior
				presetOf[id] = prior.Preset
				names[fmt.Sprint(prior.Preset["name"])] = true
			}
			res.Skipped++
			continue
		}
		d.logf("Syncing %s", pl.pkg.Title)
		sp, err := install(ctx, d, doc, iwads, engine, pl, names)
		if err != nil {
			warn("%s: %v", pl.pkg.Title, err)
			if hadPrior {
				newPkgs[id] = prior
				presetOf[id] = prior.Preset
				names[fmt.Sprint(prior.Preset["name"])] = true
			}
			res.Skipped++
			continue
		}
		newPkgs[id] = sp
		presetOf[id] = sp.Preset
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

	// Phase 3: write the launcher and couch-doom files.
	// One separator per collection, named after it. The legacy single section is always
	// cleaned up so older syncs migrate.
	var groups []runner.Group
	gi := map[string]int{}
	for _, id := range pkgIDs {
		pr := presetOf[id]
		if pr == nil {
			continue
		}
		g := groupOf[id]
		i, ok := gi[g]
		if !ok {
			i = len(groups)
			gi[g] = i
			groups = append(groups, runner.Group{Title: g})
		}
		groups[i].Presets = append(groups[i].Presets, pr)
	}
	titles := doc.ReplaceGroups(append(append([]string{}, d.State.Groups...), d.Cfg.Section), groups)
	name := ""
	for _, e := range doc.Engines() {
		if e.ID == engine {
			name = e.Name
		}
	}
	standalone.Finish(doc, *d.Cfg, name, titles)
	if err := doc.Save(); err != nil {
		return res, fmt.Errorf("writing options.json: %w", err)
	}
	d.State.Groups = titles
	d.logf("Updated %d preset(s) in %d group(s): %s", len(presetOf), len(titles), strings.Join(titles, ", "))

	var oldKeys []string
	set := map[string]couchdoom.Entry{}
	for _, p := range d.State.Packages {
		if p.DescKey != "" {
			oldKeys = append(oldKeys, p.DescKey)
		}
	}
	for id, sp := range newPkgs {
		if sp.DescKey == "" {
			continue
		}
		if pl := plans[id]; pl != nil {
			set[sp.DescKey] = describe(pl.pkg, pl.release, tax)
		}
	}
	if d.Cfg.CouchDoomStateDir != "" {
		if err := couchdoom.Update(d.Cfg.CouchDoomStateDir, oldKeys, set); err != nil {
			warn("couch-doom descriptions not updated: %v", err)
		}
		if d.LocateCouchDoom != nil {
			if exe, st := d.LocateCouchDoom(); exe != "" && st != "" && filepath.Clean(st) != filepath.Clean(d.Cfg.CouchDoomStateDir) {
				warn("couch-doom at %s reads descriptions from %s, but they were written to %s; fix the couch-doom state folder in Settings", exe, st, d.Cfg.CouchDoomStateDir)
			}
		}
	}

	// Without couch-doom on the device nobody reads its launchers.
	if d.Cfg.CouchDoomStateDir != "" || d.Cfg.CouchDoomPath != "" {
		if r, err := portlaunch.Update(doc, *d.Cfg, titles); err != nil {
			warn("couch-doom launchers not updated: %v", err)
		} else {
			d.logf("couch-doom launchers: %s", strings.Join(r.Written, ", "))
			for _, sk := range r.Skipped {
				d.logf("couch-doom launcher left out, %s", sk)
			}
			if r.Note != "" {
				warn("%s", r.Note)
			}
		}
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

func resolve(ctx context.Context, d Deps, doc *runner.Doc, iwads *iwadIndex, packageID string) (*plan, error) {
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
	if rel, err := d.Client.Release(ctx, releaseID); err == nil {
		pl.release = rel
	}
	switch {
	case m.Iwad == nil:
		// The release names no IWAD (the server has no game data for it). Use the configured
		// fallback, DoomRunnerPlus's default IWAD, then DOOM2.WAD, which most maps target.
		pl.iwadPath = doc.FindIWAD(d.Cfg.DefaultIWAD)
		if pl.iwadPath == "" {
			pl.iwadPath = doc.DefaultIWAD()
		}
		if pl.iwadPath == "" {
			pl.iwadPath = doc.FindIWAD("DOOM2.WAD")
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

// OtherGroup names the group of packages that are in no collection.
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

// selectedPackages lists the package IDs of a choice of game, each once, with the name of the
// group it shows in: the first chosen collection holding it, for a package chosen on its own the
// first collection on the server holding it, else OtherGroup. A choice holds collection ids,
// package ids (IsPackageChoice) and OtherCollection.
func selectedPackages(ctx context.Context, d Deps, game string, selected []string, warn func(string, ...any)) ([]string, map[string]string, error) {
	if d.Client.OnWait == nil {
		d.Client.OnWait = func(m string) { d.logf("%s", m) }
	}
	d.logf("Reading collections from the server")
	cols, err := d.Client.Collections(ctx)
	if err != nil {
		return nil, nil, err
	}
	byID := map[string]bmm.Collection{}
	homeOf := map[string]string{} // package -> first collection holding it
	for _, c := range cols {
		byID[c.CollectionID] = c
		for _, p := range c.PackageIDs {
			if _, ok := homeOf[p]; !ok {
				homeOf[p] = c.Name
			}
		}
	}
	var pkgIDs []string
	groupOf := map[string]string{}
	add := func(p, group string) {
		if _, seen := groupOf[p]; !seen {
			groupOf[p] = group
			pkgIDs = append(pkgIDs, p)
		}
	}
	// Whole collections first, so a package also chosen on its own keeps the chosen
	// collection's group.
	for _, id := range selected {
		if IsPackageChoice(id) || IsGameChoice(id) || id == GamesCollection {
			continue
		}
		if id == OtherCollection {
			rel, err := d.Client.ReleasedPackages(ctx, game)
			if err != nil {
				return nil, nil, err
			}
			var loose []string
			for p := range rel {
				if _, inCol := homeOf[p]; !inCol {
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
				add(p, OtherGroup)
			}
			continue
		}
		c, ok := byID[id]
		if !ok {
			warn("collection %s no longer exists on the server", id)
			continue
		}
		for _, p := range c.PackageIDs {
			add(p, c.Name)
		}
	}
	for _, id := range selected {
		if !IsPackageChoice(id) {
			continue
		}
		g, ok := homeOf[id]
		if !ok {
			g = OtherGroup
		}
		add(id, g)
	}
	return pkgIDs, groupOf, nil
}

func install(ctx context.Context, d Deps, doc *runner.Doc, iwads *iwadIndex, engine string, pl *plan, names map[string]bool) (state.Package, error) {
	m := pl.manifest
	var paths []string
	var isMap []bool
	dirs := map[string]bool{}
	var dirList []string
	for _, e := range m.LoadOrder {
		dir := filepath.Join(d.Cfg.LibraryDir, "releases", fsutil.SafeName(e.ReleaseID))
		p, err := fetch.Ensure(ctx, d.Client, fetch.File{FileID: e.FileID, Name: e.Name, Size: e.Size, Sha256: e.Sha256}, dir, d.Progress)
		if err != nil {
			return state.Package{}, err
		}
		loads := []string{p}
		if strings.EqualFold(filepath.Ext(p), ".zip") {
			// A zip that only wraps WADs cannot be loaded by the engine as it is.
			files, skipped, wrapped, err := unpack.WrappedVerify(p, filepath.Join(dir, "unpacked"), d.Cfg.VerifyFiles)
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
		for _, l := range loads {
			paths = append(paths, l)
			isMap = append(isMap, e.Role == "pwad")
		}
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
	game := runner.GameOfIWAD(iwad)
	base := ""
	if m.Iwad != nil {
		var err error
		if base, err = iwads.original(ctx, m.Iwad.GameID, iwad); err != nil {
			return state.Package{}, err
		}
		if game.Engine == runner.EngineStrife {
			iwads.voices(ctx, m.Iwad.GameID, iwad)
		}
	}
	engine = doc.EngineFor(engine, game)
	name := pl.pkg.Title
	if names[name] {
		name = fmt.Sprintf("%s (%s)", pl.pkg.Title, m.RootReleaseID)
	}
	names[name] = true
	key := filepath.Base(paths[0]) // couch-doom matches descriptions by the loaded file's name
	for i, p := range paths {
		if isMap[i] {
			key = filepath.Base(p)
			break
		}
	}
	maps, mods, after := splitLoadOrder(paths, isMap)
	preset := runner.NewPreset(name, engine, iwad, maps, mods, after)
	if !d.Cfg.SharedSaves {
		// One save folder per package, so maps cannot overwrite each other's saved games and a
		// new version of the same package keeps its saves.
		// The port part is filled in per source port when the launcher files are written.
		saves := d.Cfg.SaveDir(pl.pkg.PackageID, "")
		if err := os.MkdirAll(saves, 0o755); err == nil {
			runner.SetSaveDir(preset, saves)
			preset[runner.BridgePackageKey] = pl.pkg.PackageID
		}
	}
	doc.FillStorage(preset)
	doc.InheritDefaults(append(append([]string{}, d.State.Groups...), d.Cfg.Section), preset)
	return state.Package{
		Title:     pl.pkg.Title,
		Port:      pl.pkg.PreferredPort,
		ReleaseID: m.RootReleaseID,
		Preset:    preset,
		DescKey:   key,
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

// names turns taxonomy IDs into display names, dropping unknown IDs.
func names(ids []string, table []bmm.Named) []string {
	byID := map[string]string{}
	for _, n := range table {
		byID[n.ID] = n.Name
	}
	var out []string
	for _, id := range ids {
		if n := byID[id]; n != "" {
			out = append(out, n)
		}
	}
	return out
}

// describe builds the text couch-doom shows for a package: a few fact lines from the catalog,
// then the description (or summary). couch-doom shows it as plain text.
func describe(p *bmm.Package, rel *bmm.Release, tax *bmm.Taxonomy) couchdoom.Entry {
	var facts []string
	if c := names(p.Categories, tax.Categories); len(c) > 0 {
		facts = append(facts, "Category: "+strings.Join(c, ", "))
	}
	if t := names(p.Tags, tax.Tags); len(t) > 0 {
		facts = append(facts, "Tags: "+strings.Join(t, ", "))
	}
	if g := names(p.Games, tax.Games); len(g) > 0 {
		facts = append(facts, "For: "+strings.Join(g, ", "))
	}
	if po := names(p.Ports, tax.Ports); len(po) > 0 {
		facts = append(facts, "Ports: "+strings.Join(po, ", "))
	}
	if v := strings.TrimSpace(p.Version); v != "" {
		facts = append(facts, "Version: "+v)
	} else if rel != nil && strings.TrimSpace(rel.Version) != "" {
		facts = append(facts, "Version: "+strings.TrimSpace(rel.Version))
	}
	desc := strings.TrimSpace(p.Description)
	if desc == "" {
		desc = strings.TrimSpace(p.Summary)
	} else if s := strings.TrimSpace(p.Summary); s != "" && !strings.Contains(desc, s) {
		desc = s + "\n\n" + desc
	}
	if rel != nil && strings.TrimSpace(rel.Notes) != "" {
		desc += "\n\nRelease notes: " + strings.TrimSpace(rel.Notes)
	}
	if len(facts) > 0 {
		desc = strings.Join(facts, "\n") + "\n\n" + desc
	}
	if r := []rune(desc); len(r) > 2000 {
		desc = string(r[:2000])
	}
	return couchdoom.Entry{Title: p.Title, Author: strings.Join(p.Authors, ", "), Description: strings.TrimSpace(desc)}
}

// splitLoadOrder places map files in the launcher's map-pack list and everything else in
// its mod list, but only when the launcher can reproduce the server's load order that way:
// all maps before all mods, or all mods before all maps. Otherwise every file goes in the
// mod list, which keeps the exact order.
func splitLoadOrder(paths []string, isMap []bool) (maps, mods []string, mapsAfterMods bool) {
	firstMap, lastMap, firstMod, lastMod := -1, -1, -1, -1
	for i, m := range isMap {
		if m {
			if firstMap < 0 {
				firstMap = i
			}
			lastMap = i
		} else {
			if firstMod < 0 {
				firstMod = i
			}
			lastMod = i
		}
	}
	switch {
	case firstMod < 0:
		return paths, nil, false
	case firstMap < 0:
		return nil, paths, false
	case lastMap < firstMod: // maps first
		return paths[:firstMod], paths[firstMod:], false
	case lastMod < firstMap: // mods first
		return paths[firstMap:], paths[:firstMap], true
	}
	return nil, paths, false
}
