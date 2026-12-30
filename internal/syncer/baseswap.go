package syncer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/fetch"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
)

// BaseQuestion asks whether the server's copy of a base game file may take the place of the one
// on this device, which is a version the maps do not accept, or whether its music may be added.
type BaseQuestion struct {
	Title string `json:"title"`
	Text  string `json:"text"`
	Yes   string `json:"yes"` // the buttons
	No    string `json:"no"`
}

func newBaseQuestion(title, file, old string, size int64) BaseQuestion {
	name := filepath.Base(file)
	return BaseQuestion{
		Title: "Your " + name + " does not fit these maps",
		Text: fmt.Sprintf("%s needs another version than the one in %s. The manager has the right one (%s). "+
			"Yours stays in the same folder as %s.", title, filepath.Dir(file), fmtSize(size), filepath.Base(old)),
		Yes: "Download it", No: "Keep mine",
	}
}

// baseSwaps remembers one sync's answers, so each file is asked about once.
type baseSwaps struct {
	answered map[string]bool // path -> already asked
	bytes    int64           // downloaded
}

// swapBase puts the server's copy of wrong's file in its place when the server offers one the
// package accepts and the player agrees. It returns nil only after the file was replaced.
func swapBase(ctx context.Context, d Deps, game, slug, title string, wrong *quake.WrongVersion, trusted []string) error {
	if d.swaps == nil {
		return wrong
	}
	f, ok := offeredVersion(ctx, d, game, slug, filepath.Base(wrong.Path), trusted)
	if !ok {
		return wrong
	}
	kept := fmt.Errorf("needs another version of %s than the one in %s. The server has the right one: sync in "+
		"the FPS Bridge window and choose \"Download it\" to use it", filepath.Base(wrong.Path), filepath.Dir(wrong.Path))
	if d.AskBase == nil || d.swaps.answered[wrong.Path] {
		return kept
	}
	d.swaps.answered[wrong.Path] = true
	old := freeName(wrong.Path)
	if !d.AskBase(ctx, newBaseQuestion(title, wrong.Path, old, f.Size)) {
		return kept
	}
	d.logf("Downloading %s from the server (%s)", filepath.Base(wrong.Path), fmtSize(f.Size))
	d.swaps.bytes += f.Size
	if d.Total != nil {
		d.Total(d.swaps.bytes)
	}
	if err := replaceKeeping(ctx, d, f, wrong.Path, old); err != nil {
		return fmt.Errorf("needs %s, and its %s could not be replaced: %w", wrong.Name, filepath.Base(wrong.Path), err)
	}
	d.logf("%s is now the server's version; yours is kept as %s", wrong.Path, filepath.Base(old))
	return nil
}

// offeredVersion is the server's file called ident of base game slug, if it is a trusted version.
func offeredVersion(ctx context.Context, d Deps, game, slug, ident string, trusted []string) (bmm.BaseGameFile, bool) {
	for _, g := range offeredFor(ctx, d, game) {
		if !strings.EqualFold(g.Slug, slug) {
			continue
		}
		for _, f := range g.Files {
			if strings.EqualFold(path.Base(f.Path), ident) && slices.ContainsFunc(trusted, func(t string) bool {
				return strings.EqualFold(strings.TrimSpace(t), f.Sha256)
			}) {
				return f, true
			}
		}
	}
	return bmm.BaseGameFile{}, false
}

// replaceKeeping downloads f beside dest, checks it, and only then moves dest to old and f into
// its place, under the name dest had.
func replaceKeeping(ctx context.Context, d Deps, f bmm.BaseGameFile, dest, old string) error {
	name := filepath.Base(dest) + ".fps-bridge"
	tmp := filepath.Join(filepath.Dir(dest), name)
	defer os.Remove(tmp + ".part") // a download that stopped is not left in the game's folder
	defer os.Remove(tmp)
	if _, err := fetch.Ensure(ctx, d.Client, fetch.File{FileID: f.FileID, Name: name, Size: f.Size, Sha256: f.Sha256}, filepath.Dir(dest), d.Progress); err != nil {
		return err
	}
	if fsutil.Exists(old) {
		return errors.New(old + " is in the way")
	}
	if err := os.Rename(dest, old); err != nil {
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		return errors.Join(err, os.Rename(old, dest))
	}
	return nil
}

// freeName is a name for the file p that no file has: p.old, p.old2, ...
func freeName(p string) string {
	name := p + ".old"
	for i := 2; ; i++ {
		if _, err := os.Lstat(name); err != nil {
			return name
		}
		name = fmt.Sprintf("%s.old%d", p, i)
	}
}
