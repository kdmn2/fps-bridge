package syncer

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/fetch"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/runner"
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

// voices puts Strife's speech, when the server has it, next to the IWAD: ports look for it there. One
// that is there already stays, and a map plays without it.
func (x *iwadIndex) voices(ctx context.Context, gameID, iwad string) {
	const name = "VOICES.WAD"
	dir := filepath.Dir(iwad)
	if x.spoken[dir] {
		return
	}
	x.spoken[dir] = true
	if _, taken, err := resolveCI(dir, name); err != nil || taken || !writable(dir) {
		return
	}
	x.ask(ctx)
	for _, g := range x.games {
		for _, f := range g.Files {
			if g.Slug != gameID || !strings.EqualFold(filepath.Base(f.Path), name) {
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
