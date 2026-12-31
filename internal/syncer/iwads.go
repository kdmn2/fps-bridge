package syncer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/fetch"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/runner"
	"fps-bridge/internal/state"
)

// iwadIndex finds a local IWAD by SHA-256, hashing the IWAD folder's files once per sync, and
// downloads the ones the server stores.
type iwadIndex struct {
	d      Deps
	dir    string // the IWAD folder
	files  []runner.IWAD
	hashed bool
	bySum  map[string]string

	asked  bool
	spoken map[string]bool // folders voices looked at
	games  []bmm.BaseGame  // the Doom games the server has an IWAD of
}

// iwadFile is an IWAD on the server.
type iwadFile struct {
	fetch.File
	GameID, Title string
}

func newIwadIndex(d Deps, doc *runner.Doc) *iwadIndex {
	return &iwadIndex{d: d, dir: doc.IWADDir(), files: doc.IWADs(), bySum: map[string]string{}, spoken: map[string]bool{}}
}

func (x *iwadIndex) find(trusted []string) (string, error) {
	if !x.hashed {
		for _, f := range x.files {
			if st, err := os.Stat(f.Path); err != nil || st.IsDir() {
				continue
			}
			sum, err := fetch.HashFile(f.Path)
			if err != nil {
				continue
			}
			if _, dup := x.bySum[sum]; !dup {
				x.bySum[sum] = f.Path
			}
		}
		x.hashed = true
	}
	for _, t := range trusted {
		if p, ok := x.bySum[strings.ToLower(t)]; ok {
			return p, nil
		}
	}
	return "", nil
}

func (x *iwadIndex) ask(ctx context.Context) {
	if !x.asked {
		x.asked = true
		x.games = offeredFor(ctx, x.d, bmm.FamilyDoom)
	}
}

// offered is the server's IWAD called want ("" = DOOM2.WAD), for a map that names no game; nil when
// it has none.
func (x *iwadIndex) offered(ctx context.Context, want string) *iwadFile {
	x.ask(ctx)
	if want = filepath.Base(want); want == "." {
		want = "DOOM2.WAD"
	}
	for _, g := range x.games {
		for _, f := range g.Files {
			if name := filepath.Base(f.Path); strings.EqualFold(name, want) {
				return &iwadFile{GameID: g.Slug, Title: g.Title,
					File: fetch.File{FileID: f.FileID, Name: fsutil.SafeName(name), Size: f.Size, Sha256: f.Sha256}}
			}
		}
	}
	return nil
}

// download puts a server's IWAD into the IWAD folder and returns its path. A file of that name that
// is there already stays: the download then goes into a folder of the library, as it does when the
// IWAD folder cannot be written.
func (x *iwadIndex) download(ctx context.Context, f iwadFile) (string, error) {
	sum := strings.ToLower(f.Sha256)
	if p, ok := x.bySum[sum]; ok {
		return p, nil
	}
	dir := x.dir
	if dir != "" {
		_, taken, err := resolveCI(dir, f.Name)
		if err != nil || taken || os.MkdirAll(dir, 0o755) != nil || !writable(dir) {
			dir = ""
		}
	}
	if dir == "" {
		dir = filepath.Join(x.d.Cfg.LibraryDir, "iwads", fsutil.SafeName(f.GameID))
	}
	p, err := fetch.Ensure(ctx, x.d.Client, f.File, dir, x.d.Progress)
	if err != nil {
		return "", err
	}
	x.bySum[sum] = p
	x.d.logf("%s: %s is in %s", f.Title, filepath.Base(p), filepath.Dir(p))
	return p, nil
}

// bySlug is a game the server has an IWAD of, nil when it has none.
func (x *iwadIndex) bySlug(ctx context.Context, slug string) *bmm.BaseGame {
	x.ask(ctx)
	for i := range x.games {
		if x.games[i].Slug == slug {
			return &x.games[i]
		}
	}
	return nil
}

// iwadOf is the IWAD among a game's files; Strife's voices are the only other file a game has.
func iwadOf(g *bmm.BaseGame) *iwadFile {
	var out *iwadFile
	for _, f := range g.Files {
		name := filepath.Base(f.Path)
		if strings.EqualFold(name, voicesFile) || out != nil && !strings.EqualFold(name, g.IdentFile) {
			continue
		}
		out = &iwadFile{GameID: g.Slug, Title: g.Title,
			File: fetch.File{FileID: f.FileID, Name: fsutil.SafeName(name), Size: f.Size, Sha256: f.Sha256}}
	}
	return out
}

// chosen are the games of a choice, each once: all the server has for GamesCollection.
func (x *iwadIndex) chosen(ctx context.Context, selected []string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(slug string) {
		if !seen[slug] {
			seen[slug] = true
			out = append(out, slug)
		}
	}
	for _, id := range selected {
		if id == GamesCollection {
			x.ask(ctx)
			for i := range x.games {
				if iwadOf(&x.games[i]) != nil {
					add(x.games[i].Slug)
				}
			}
			if len(x.games) == 0 { // the server could not be asked: keep what is here
				for slug := range x.d.State.DoomGames {
					add(slug)
				}
			}
		} else if IsGameChoice(id) {
			add(strings.TrimPrefix(id, gamePrefix))
		}
	}
	return out
}

// lacking are the IWADs a game still has to download: its own and its original's.
func (x *iwadIndex) lacking(ctx context.Context, slug string) []iwadFile {
	var out []iwadFile
	for _, s := range []string{slug, x.requires(ctx, slug)} {
		if g := x.bySlug(ctx, s); g != nil {
			if f := iwadOf(g); f != nil {
				if p, _ := x.find([]string{f.Sha256}); p == "" {
					out = append(out, *f)
				}
			}
		}
	}
	return out
}

func (x *iwadIndex) requires(ctx context.Context, slug string) string {
	if g := x.bySlug(ctx, slug); g != nil {
		return g.Requires
	}
	return ""
}

// fetchGame is the server's IWAD of a game on this device, downloaded when it is not here.
func (x *iwadIndex) fetchGame(ctx context.Context, slug string) (path, title string, err error) {
	g := x.bySlug(ctx, slug)
	if g == nil || iwadOf(g) == nil {
		return "", "", fmt.Errorf("the server has no IWAD of the game %q (any more)", slug)
	}
	f := iwadOf(g)
	if p, err := x.find([]string{f.Sha256}); p != "" || err != nil {
		return p, g.Title, err
	}
	p, err := x.download(ctx, *f)
	if err != nil {
		return "", "", fmt.Errorf("downloading the IWAD of %s: %w", g.Title, err)
	}
	return p, g.Title, nil
}

// original finds or downloads the IWAD an add-on needs besides its own (Deathkings: Hexen's); "" for
// a whole game. slug is the add-on's game on the server.
func (x *iwadIndex) original(ctx context.Context, slug, iwad string) (string, error) {
	game := runner.GameOfIWAD(iwad)
	if game.Needs() == "" {
		return "", nil
	}
	if r := x.requires(ctx, slug); r != "" && x.bySlug(ctx, r) != nil {
		p, _, err := x.fetchGame(ctx, r)
		return p, err
	}
	for _, f := range x.files {
		if runner.GameOfIWAD(f.Path).Title == game.Needs() {
			return f.Path, nil
		}
	}
	return "", fmt.Errorf("%s needs the IWAD of %s too, which is neither in the IWAD folder nor on the server", game.Title, game.Needs())
}

// game readies a game to be played on its own.
func (x *iwadIndex) game(ctx context.Context, slug string) (state.DoomGame, error) {
	p, title, err := x.fetchGame(ctx, slug)
	if err != nil {
		return state.DoomGame{}, err
	}
	base, err := x.original(ctx, slug, p)
	if err != nil {
		return state.DoomGame{}, err
	}
	if runner.GameOfIWAD(p).Engine == runner.EngineStrife {
		x.voices(ctx, slug, p)
	}
	x.d.logf("%s is ready to play", title)
	return state.DoomGame{Title: title, IWAD: p, BaseIWAD: base}, nil
}

const voicesFile = "VOICES.WAD"

// voices puts Strife's speech, when the server has it, next to the IWAD: ports look for it there. One
// that is there already stays, and a map plays without it.
func (x *iwadIndex) voices(ctx context.Context, gameID, iwad string) {
	const name = voicesFile
	dir := filepath.Dir(iwad)
	if x.spoken[dir] {
		return
	}
	x.spoken[dir] = true
	if _, taken, err := resolveCI(dir, name); err != nil || taken || !writable(dir) {
		return
	}
	r := x.requires(ctx, gameID) // the Veteran Edition speaks with Strife's
	for _, g := range x.games {
		for _, f := range g.Files {
			if g.Slug != gameID && (r == "" || g.Slug != r) || !strings.EqualFold(filepath.Base(f.Path), name) {
				continue
			}
			if _, err := fetch.Ensure(ctx, x.d.Client, fetch.File{FileID: f.FileID, Name: name, Size: f.Size, Sha256: f.Sha256}, dir, x.d.Progress); err != nil {
				x.d.logf("%s: its voices were not downloaded: %v", g.Title, err)
			} else {
				x.d.logf("%s: %s is in %s", g.Title, name, dir)
			}
			return
		}
	}
}

// named finds the player's own IWAD of a game by its file name: for a game whose right versions the
// server does not know.
func (x *iwadIndex) named(want string) string {
	for _, f := range x.files {
		if want != "" && strings.EqualFold(filepath.Base(f.Path), filepath.Base(want)) && fsutil.Exists(f.Path) {
			return f.Path
		}
	}
	return ""
}

// writable reports whether a file can be made in dir.
func writable(dir string) bool {
	t, err := os.CreateTemp(dir, ".fps-bridge-*")
	if err != nil {
		return false
	}
	t.Close()
	os.Remove(t.Name())
	return true
}
