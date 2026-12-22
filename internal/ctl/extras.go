package ctl

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/config"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/playlog"
)

// Pictures and play times for the Play list. Both come from the server and are kept in the data
// folder, so the list looks the same offline.

func picturesDir() string { return filepath.Join(config.DataDir(), "pictures") }

// pictureFile is where a package's picture is kept: the name holds the picture's id, so a new
// main image on the server is a new file.
func pictureFile(packageID string, ref *bmm.ScreenshotRef) string {
	return filepath.Join(picturesDir(), fsutil.SafeName(packageID)+"."+fsutil.SafeName(ref.ScreenshotID)+".webp")
}

// PictureOf is the kept picture of a package, "" without one.
func PictureOf(packageID string) string {
	if packageID == "" {
		return ""
	}
	prefix := fsutil.SafeName(packageID) + "."
	es, _ := os.ReadDir(picturesDir())
	for _, e := range es {
		if strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), ".webp") {
			return filepath.Join(picturesDir(), e.Name())
		}
	}
	return ""
}

// UpdatePictures fetches the pictures of the packages on this device that are new or changed and
// removes those no longer used. It reports whether anything changed.
func (c *Controller) UpdatePictures(ctx context.Context, lib []LibraryCollection) bool {
	cfg := c.Config()
	cl := bmm.New(cfg.ServerURL, cfg.Token)
	keep := map[string]bool{}
	changed := false
	for _, col := range lib {
		for _, it := range col.Items {
			if !it.Downloaded || it.Picture == nil {
				continue
			}
			f := pictureFile(it.ID, it.Picture)
			if keep[filepath.Base(f)] {
				continue
			}
			keep[filepath.Base(f)] = true
			if fsutil.Exists(f) {
				continue
			}
			b, err := cl.Picture(ctx, *it.Picture)
			if err != nil || len(b) == 0 {
				if ctx.Err() != nil {
					return changed
				}
				continue
			}
			if os.MkdirAll(picturesDir(), 0o755) == nil && fsutil.WriteFileAtomic(f, b, 0o644) == nil {
				changed = true
			}
		}
	}
	es, _ := os.ReadDir(picturesDir())
	for _, e := range es {
		if strings.HasSuffix(e.Name(), ".webp") && !keep[e.Name()] {
			os.Remove(filepath.Join(picturesDir(), e.Name()))
			changed = true
		}
	}
	return changed
}

func totalsFile() string { return filepath.Join(config.DataDir(), "play-totals.json") }

// UpdatePlayTotals keeps the server's play times, which cover every device.
func (c *Controller) UpdatePlayTotals(ctx context.Context) error {
	api := devicesAPI(c.Config())
	if api == nil {
		return nil
	}
	ts, err := api.PlayTotals(ctx)
	if err != nil {
		return err
	}
	b, err := json.Marshal(ts)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(totalsFile(), b, 0o644)
}

// playTotals are the play times by "<game>|<package id>": the server's for packages it knows, with
// this device's plays it has not got yet; else this device's own.
func playTotals() map[string]playlog.Total {
	plays := playlog.Open(config.DataDir()).Plays()
	out := playlog.Totals(plays)
	var server []bmm.PlayTotal
	if b, err := os.ReadFile(totalsFile()); err != nil || json.Unmarshal(b, &server) != nil {
		return out
	}
	var waiting []playlog.Play
	for _, p := range plays {
		if !p.Reported {
			waiting = append(waiting, p)
		}
	}
	extra := playlog.Totals(waiting)
	for _, s := range server {
		k := s.Family + "|" + s.PackageID
		t := playlog.Total{Last: s.LastPlayedAt, Seconds: s.Seconds, Plays: s.Plays, Failed: s.LastFailed}
		if e, ok := extra[k]; ok {
			t.Seconds, t.Plays = t.Seconds+e.Seconds, t.Plays+e.Plays
		}
		// Reported since the totals were fetched: this device knows better.
		if own, ok := out[k]; ok {
			if own.Last.After(t.Last.Add(time.Second)) {
				t.Last, t.Failed = own.Last, own.Failed
			}
			t.Seconds, t.Plays = max(t.Seconds, own.Seconds), max(t.Plays, own.Plays)
		}
		out[k] = t
	}
	return out
}

// Continue is the item played last, on any device, nil when nothing was played.
func Continue(items []PlayItem) *PlayItem {
	var best *PlayItem
	for i := range items {
		if p := &items[i]; p.ID != "" && !p.Last.IsZero() && (best == nil || p.Last.After(best.Last)) {
			best = p
		}
	}
	return best
}
