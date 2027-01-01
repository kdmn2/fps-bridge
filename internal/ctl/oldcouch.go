package ctl

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"fps-bridge/internal/config"
	"fps-bridge/internal/couchdoom"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/runner"
	"fps-bridge/internal/state"
)

const keptPresets = "doomrunner-presets.json"

// ForgetCouchDoom takes back, once, what bridges up to v0.29 wrote for couch-doom: the launchers and
// descriptions in its settings, and the launcher files in the library. couch-doom itself and the
// saved games stay. While couch-doom runs, which writes its settings when it closes, it waits for
// the next start. done says what was done, "" when there was nothing to do.
func ForgetCouchDoom(cfg *config.Config, cfgPath string) (done string, err error) {
	st, err := state.Load(config.DataDir())
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cfg.LibraryDir, "launchers")
	own := filepath.Join(dir, "doom-bridge.json")
	if cfg.CouchDoomStateDir == "" && len(st.CouchDoomKeys) == 0 && len(st.Groups) == 0 && !fsutil.Exists(own) {
		return "", nil
	}
	if runner.ProcessRunning("couchdoom") || runner.ProcessRunning("couch-doom") {
		return "", nil
	}
	theirs := cfg.CouchDoomStateDir
	if theirs == "" {
		theirs = couchdoom.StateDir(fsutil.Home(), filepath.SplitList(os.Getenv("PATH")))
	}
	if theirs != "" {
		if err := couchdoom.Forget(theirs, dir, st.CouchDoomKeys); err != nil {
			return "", fmt.Errorf("couch-doom's settings: %w", err)
		}
	}
	kept, err := keepOwnPresets(own, append([]string{cfg.Section, "FPS Bridge", "Doom Bridge"}, st.Groups...))
	if err != nil {
		return "", err
	}
	if err := removeLaunchers(dir); err != nil {
		return "", err
	}
	st.CouchDoomKeys, st.Groups = nil, nil
	if err := st.Save(); err != nil {
		return "", err
	}
	cfg.CouchDoomStateDir, cfg.Section = "", ""
	if err := cfg.Save(cfgPath); err != nil {
		return "", err
	}
	done = "The maps of FPS Bridge are no longer in couch-doom's menu."
	if kept != "" {
		done += " Your own presets are kept in " + kept + "."
	}
	return done, nil
}

// keepOwnPresets copies the presets file to the data folder when it holds presets that are not below
// one of the bridge's titles: they were imported from DoomRunnerPlus, or made by hand.
func keepOwnPresets(file string, titles []string) (string, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var doc struct {
		Presets []struct {
			Name      string `json:"name"`
			Separator bool   `json:"separator"`
		} `json:"presets"`
	}
	mine := json.Unmarshal(data, &doc) != nil // not readable: better kept
	below := ""
	for _, p := range doc.Presets {
		if p.Separator {
			below = strings.Trim(strings.TrimSpace(p.Name), "-– ")
		} else if below == "" || !slices.Contains(titles, below) {
			mine = true
		}
	}
	if !mine {
		return "", nil
	}
	to := filepath.Join(config.DataDir(), keptPresets)
	if err := os.MkdirAll(config.DataDir(), 0o755); err != nil {
		return "", err
	}
	return to, fsutil.WriteFileAtomic(to, data, 0o644)
}

// removeLaunchers deletes the files the bridge wrote into dir, a folder of its own in the library:
// one per port, its presets file with its backups, and the folders of the first versions.
func removeLaunchers(dir string) error {
	es, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var errs []error
	for _, e := range es {
		p := filepath.Join(dir, e.Name())
		switch {
		case e.IsDir() && fsutil.Exists(filepath.Join(p, "options.json")):
			errs = append(errs, os.Remove(filepath.Join(p, "options.json")))
			os.Remove(p) // unless something else is in it
		case !e.IsDir() && (strings.EqualFold(filepath.Ext(p), ".json") || strings.Contains(e.Name(), ".json.bridge-")):
			errs = append(errs, os.Remove(p))
		}
	}
	os.Remove(dir)
	return errors.Join(errs...)
}
