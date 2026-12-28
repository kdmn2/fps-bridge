package savesync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/state"
)

// Conflict is a save that changed here and on the server: one file, or a Quake II save slot, whose
// files belong together. The player settles it with Settle.
type Conflict struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"` // whose it is: a map, "Quake II (baseq2)", a port
	What        string    `json:"what"`  // which of its saves
	Here        time.Time `json:"here"`  // when each side was last changed
	Server      time.Time `json:"server"`
	conflicting bool
}

// conflictGroup is what a file is settled with: "scope|path", or for Quake II "scope|its folder".
func conflictGroup(scope, path string) (id string, slot bool) {
	if segs := strings.Split(path, "/"); len(segs) == 3 && (segs[0] == "quake2" || segs[0] == "vkquake2") {
		return baseKey(scope, segs[0]+"/"+segs[1]), true
	}
	return baseKey(scope, path), false
}

// saveName names a group for people.
func saveName(scope, path string, slot bool) string {
	name := path[strings.LastIndex(path, "/")+1:]
	switch {
	case slot:
		dir := strings.Split(path, "/")[1]
		if n, ok := strings.CutPrefix(dir, "save"); ok && n == "0" {
			return "autosave"
		} else if ok && n != "" {
			return "save " + n
		} else if dir == "current" {
			return "game in progress"
		}
		return dir
	case strings.HasPrefix(scope, "engine/") && name == "defaults.cfg":
		return "your settings for every mod"
	case hasExt(name, configExts):
		return "settings (" + name + ")"
	}
	return name
}

// conflictList gathers the files into groups; a group counts when one of its files conflicts.
type conflictList map[string]*Conflict

func (c conflictList) add(st *state.State, l localFile, r time.Time, conflicts bool) {
	id, slot := conflictGroup(l.scope, l.path)
	g := c[id]
	if g == nil {
		g = &Conflict{ID: id, Title: scopeTitle(st, l.scope), What: saveName(l.scope, l.path, slot)}
		c[id] = g
	}
	g.conflicting = g.conflicting || conflicts
	if l.mod.After(g.Here) {
		g.Here = l.mod
	}
	if r.After(g.Server) {
		g.Server = r
	}
}

func (c conflictList) sorted() []Conflict {
	var out []Conflict
	for _, g := range c {
		if g.conflicting {
			out = append(out, *g)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Title != b.Title {
			return strings.ToLower(a.Title)+a.Title < strings.ToLower(b.Title)+b.Title
		}
		return a.ID < b.ID
	})
	return out
}

// unsettled reports whether l and r differ and neither is the version last synced (b). A conflict
// whose copy the player removed is settled: the local file wins.
func unsettled(l localFile, r string, b state.SaveBase, hasB bool) bool {
	if l.sha == r || hasB && (b.SHA256 == r || b.SHA256 == l.sha) {
		return false
	}
	return !(hasB && b.ConflictSHA == r && (b.ConflictFile == "" || !fsutil.Exists(b.ConflictFile)))
}

// waitingSlots finds the save slots with a conflict in them. No file of theirs is synced until the
// player settles it: a slot put together from two games is worthless.
func waitingSlots(local map[string]localFile, remote map[string]bmm.SaveItem, bases map[string]state.SaveBase) map[string]bool {
	out := map[string]bool{}
	for k, l := range local {
		id, slot := conflictGroup(l.scope, l.path)
		if r, ok := remote[k]; ok && slot {
			b, hasB := bases[k]
			out[id] = out[id] || unsettled(l, r.SHA256, b, hasB)
		}
	}
	return out
}

// waits reports whether file k is held back: part of a waiting slot, and not itself the conflict.
func waits(slots map[string]bool, k string, l localFile, hasL bool, r bmm.SaveItem, hasR bool, b state.SaveBase, hasB bool) bool {
	scope, path, _ := strings.Cut(k, "|")
	id, _ := conflictGroup(scope, path)
	if !slots[id] || hasL && hasR && l.sha == r.SHA256 {
		return false
	}
	return !(hasL && hasR && unsettled(l, r.SHA256, b, hasB))
}

// setAside renames a file to <name>.before-pull-<time><ext>, which no sync touches.
func setAside(path string) error {
	ext := filepath.Ext(path)
	stem := strings.TrimSuffix(path, ext) + ".before-pull-" + time.Now().Format("20060102-150405")
	to := stem + ext
	for i := 2; ; i++ {
		if _, err := os.Lstat(to); os.IsNotExist(err) {
			return os.Rename(path, to)
		}
		to = fmt.Sprintf("%s-%d%s", stem, i, ext)
	}
}

// Settle ends the conflict id (Conflict.ID). With useServer the server's files replace this
// device's, which are kept beside them as <name>.before-pull-<time>. Otherwise this device's win:
// the next Sync uploads them, and the server keeps its version as an older one. The caller syncs
// right after and stores the state.
func Settle(ctx context.Context, d Deps, id string, useServer bool) error {
	d.adoptSpace()
	ts := targets(d.Cfg, d.State, d.Game)
	local, remote, keys, err := bothSides(ctx, d, ts)
	if err != nil {
		return err
	}
	var mine []string
	slot, both := false, false
	for _, k := range keys {
		scope, path, _ := strings.Cut(k, "|")
		if g, s := conflictGroup(scope, path); g == id {
			mine, slot = append(mine, k), s
			_, l := local[k]
			_, r := remote[k]
			both = both || l && r
		}
	}
	if !both {
		return errors.New("that save is no longer on both sides")
	}
	dropCopy := func(k string) {
		if f := d.State.Saves[k].ConflictFile; f != "" && strings.Contains(filepath.Base(f), ".conflict-") {
			os.Remove(f) // the server has it
		}
	}
	if !useServer {
		for _, k := range mine {
			l, hasL := local[k]
			if r, hasR := remote[k]; hasL && hasR && l.sha != r.SHA256 {
				dropCopy(k)
				d.State.Saves[k] = state.SaveBase{Version: r.Version, SHA256: r.SHA256}
			}
		}
		return nil
	}
	data := map[string][]byte{} // all of it first, so a slot never ends up half replaced
	for _, k := range mine {
		r, hasR := remote[k]
		if l, hasL := local[k]; !hasR || hasL && l.sha == r.SHA256 {
			continue
		}
		b, err := d.API.Get(ctx, d.space(), r.Scope, r.Path)
		if err != nil {
			return fmt.Errorf("%s: %w", r.Path, err)
		}
		if hashBytes(b) != r.SHA256 {
			return fmt.Errorf("%s: the download did not match", r.Path)
		}
		data[k] = b
	}
	for _, k := range mine {
		l, hasL := local[k]
		r, hasR := remote[k]
		b, changed := data[k]
		if hasL && (changed || slot && !hasR) { // a slot's other files belong to the version that goes
			if err := setAside(l.abs); err != nil {
				return err
			}
		}
		if !changed {
			continue
		}
		mod, _ := time.Parse(time.RFC3339, r.ModifiedAt)
		if err := writeLocal(resolve(ts, r.Scope, r.Path), b, mod); err != nil {
			return err
		}
		dropCopy(k)
		d.State.Saves[k] = state.SaveBase{Version: r.Version, SHA256: r.SHA256}
		d.logf("Took the server's %s", r.Path)
	}
	return nil
}
