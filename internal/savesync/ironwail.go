package savesync

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"fps-bridge/internal/config"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/state"
)

// MoveIronwailSaves brings Ironwail's saves to the folder the installed build reads. Builds differ
// (quake.Port.IronwailUserDir): some use the gamedir, others ~/.ironwail/<gamedir>, and after
// changing from one to the other the saves would be missing from the Load menu. Only saves known
// to be Ironwail's are taken: other ports write files of the same names into the gamedir. They
// are copied, and then leave the gamedir only when another port's saves are synced from there.
// Nothing is lost: a save that gives way to a newer one is kept as <name>.before-pull-<time>.
func MoveIronwailSaves(cfg *config.Config, st *state.State, home string, logf func(string, ...any)) {
	var port *quake.Port
	others := false
	consider := func(p *quake.Port) {
		switch {
		case p == nil || p.Problem() != "":
		case !p.IsIronwail():
			others = true
		case port == nil:
			port = p
		}
	}
	consider(cfg.QuakePort())
	for i := range cfg.Quake.Ports {
		consider(&cfg.Quake.Ports[i])
	}
	if port == nil {
		return
	}
	userDir, known := port.IronwailUserDir()
	if !known {
		return
	}
	move := func(scope, gd, gamedir string) {
		if !fsutil.Exists(gd) {
			return
		}
		user := quake.IronwailUserDirs(home, gamedir)[0]
		from, to := user, gd
		if userDir {
			from, to = gd, user
		}
		shared := others && from == gd // another port's saves are synced from there
		if n := moveSaves(st, scope+"|"+config.Slug(port.Name)+"/", from, to, shared, logf); n > 0 {
			logf("%s: %d save(s) put where this Ironwail looks for them (%s)", scopeTitle(st, scope), n, to)
		}
	}
	var ids []string
	for id, p := range st.Quake {
		if p.GameOf() == config.GameQuake && p.AddonOf == "" && p.BaseDir != "" && p.Gamedir != "" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		p := st.Quake[id]
		move("package/"+id, filepath.Join(p.BaseDir, p.Gamedir), p.Gamedir)
	}
	if base := expand(cfg.For(config.GameQuake).BaseDir); base != "" {
		for _, folder := range quake.SpecFor(config.GameQuake).Reserved() {
			move("engine/"+config.GameQuake+"-"+strings.ToLower(folder), filepath.Join(base, folder), folder)
		}
	}
}

// moveSaves does it for one folder pair and returns how many saves were added or renewed in to.
// key + name is a save's key in st.Saves.
func moveSaves(st *state.State, key, from, to string, shared bool, logf func(string, ...any)) int {
	entries, _ := os.ReadDir(from)
	n := 0
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || skipName(name) || !hasExt(name, quakeSaveExts) {
			continue
		}
		src, dst := filepath.Join(from, name), filepath.Join(to, name)
		info, err := e.Info()
		if err != nil || info.Size() > maxFileBytes {
			continue
		}
		data, err := os.ReadFile(src)
		if err != nil {
			continue
		}
		sha := hashBytes(data)
		b, hasB := st.Saves[key+name]
		// Ironwail's: synced as such with this content, or waiting there as a conflict; without a
		// record only when no other port could have written it.
		if !(hasB && (b.SHA256 == sha || b.ConflictSHA != "")) && (hasB || shared) {
			continue
		}
		aside := func(path string) error {
			ext := filepath.Ext(path)
			return os.Rename(path, strings.TrimSuffix(path, ext)+".before-pull-"+time.Now().Format("20060102-150405")+ext)
		}
		fail := func(err error) { logf("Warning: %s", fmt.Sprintf("%s: %v", name, err)) }
		cur, err := os.ReadFile(dst)
		switch {
		case err != nil && !os.IsNotExist(err):
			fail(err)
			continue
		case err == nil && hashBytes(cur) == sha:
		case err == nil:
			at, serr := os.Stat(dst)
			if serr != nil {
				continue
			}
			if !at.ModTime().Before(info.ModTime()) { // the game's own is newer: it stays
				if shared {
					if err := aside(src); err != nil {
						fail(err)
					}
				}
				continue
			}
			if err := aside(dst); err != nil {
				fail(err)
				continue
			}
			fallthrough
		default:
			if err := writeLocal(dst, data, info.ModTime()); err != nil {
				fail(err)
				continue
			}
			n++
		}
		if shared {
			if err := os.Remove(src); err != nil {
				fail(err)
			}
		}
	}
	return n
}
