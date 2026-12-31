// Package standalone lets fps-bridge keep its own presets file, so DoomRunnerPlus is not needed.
//
// The file is in DoomRunner's format (couch-doom reads it as a launcher). fps-bridge keeps its
// engine list, IWAD folder and launch settings from its own configuration, and the presets it
// syncs; any presets imported from DoomRunnerPlus stay as they were.
package standalone

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"fps-bridge/internal/config"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/portlaunch"
	"fps-bridge/internal/runner"
)

// Engines returns the configured ports that can be started, as DoomRunner engines.
func Engines(cfg config.Config) []runner.Engine {
	var out []runner.Engine
	for _, p := range cfg.Ports {
		if p.Name == "" || runner.ProgramProblem(p.Path) != "" {
			continue
		}
		fam := p.Family
		if fam == "" {
			fam = "PrBoom"
		}
		out = append(out, runner.Engine{Name: p.Name, Path: p.Path, Family: fam, ConfigDir: p.ConfigDir})
	}
	return out
}

// Open returns the document presets are written to: fps-bridge's own file, created or
// refreshed from the configuration.
func Open(cfg config.Config) (*runner.Doc, error) {
	path := cfg.StandalonePath()
	var doc *runner.Doc
	if fsutil.Exists(path) {
		var err error
		if doc, err = runner.Load(path); err != nil {
			return nil, err
		}
	} else {
		doc = runner.NewDoc(path)
	}
	engines := Engines(cfg)
	if len(engines) == 0 {
		return nil, errors.New("no source port is set up: open Settings > Source ports and press Scan this device")
	}
	doc.SetEngines(engines)
	if cfg.IWADDir != "" {
		doc.SetIWADDir(cfg.IWADDir)
	} else if doc.IWADDir() == "" {
		doc.SetIWADDir(filepath.Join(cfg.LibraryDir, "iwads")) // where a sync puts the server's IWADs
	}
	return doc, nil
}

// Import copies DoomRunnerPlus's options file to fps-bridge's own file (once; an existing one
// is kept) and returns a configuration that has the ports and IWAD folder it contained.
// Ports already configured keep their settings.
func Import(cfg config.Config) (config.Config, error) {
	old, err := runner.Load(cfg.OptionsPath)
	if err != nil {
		return cfg, err
	}
	if !old.UsesAbsolutePaths() {
		return cfg, errors.New("DoomRunnerPlus is set to store relative paths, so its presets cannot be copied to another folder; enable absolute paths there first")
	}
	for _, e := range old.Engines() {
		if cfg.PortByName(e.Name) != nil {
			continue
		}
		fam := e.Family
		if fam == "" {
			fam = runner.GuessFamily(e.Path)
		}
		cfg.Ports = append(cfg.Ports, config.Port{Name: e.Name, Path: e.Path, Family: fam, ConfigDir: e.ConfigDir})
	}
	if cfg.IWADDir == "" {
		cfg.IWADDir = old.IWADDir()
	}
	if dst := cfg.StandalonePath(); !fsutil.Exists(dst) {
		if err := old.WriteCopy(dst); err != nil {
			return cfg, err
		}
	}
	return cfg, nil
}

// Scan adds the source ports found on this device to the configuration (existing entries are
// left as they are) and returns the names added.
func Scan(cfg config.Config) (config.Config, []string) {
	home := fsutil.Home()
	cfg = Prune(cfg)
	var added []string
	for _, f := range runner.ScanPorts(home, filepath.SplitList(os.Getenv("PATH"))) {
		if cfg.PortByName(f.Name) != nil {
			continue
		}
		cfg.Ports = append(cfg.Ports, config.Port{Name: f.Name, Path: f.Path, Family: f.Family, ConfigDir: f.ConfigDir})
		added = append(added, f.Name)
	}
	return cfg, added
}

// Prune drops ports whose program is gone or is not executable, so only ports that really
// exist on this device are listed and launched.
func Prune(cfg config.Config) config.Config {
	var keep []config.Port
	for _, p := range cfg.Ports {
		if runner.ProgramProblem(p.Path) == "" {
			keep = append(keep, p)
		}
	}
	cfg.Ports = keep
	return cfg
}

// AddPort adds a program by path, guessing its name, family and config folder.
func AddPort(cfg config.Config, path string) (config.Config, error) {
	path = strings.TrimSpace(path)
	if why := runner.ProgramProblem(path); why != "" {
		return cfg, errors.New(why)
	}
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if cfg.PortByName(name) != nil {
		return cfg, errors.New(name + " is already in the list")
	}
	fam := runner.GuessFamily(name)
	if fam == "" {
		fam = "PrBoom"
	}
	cfg.Ports = append(cfg.Ports, config.Port{Name: name, Path: path, Family: fam, ConfigDir: runner.ConfigDirFor(fsutil.Home(), name)})
	return cfg, nil
}

// Finish applies the launch settings to the document's own presets and the default port.
func Finish(doc *runner.Doc, cfg config.Config, engineName string, owned []string) {
	portlaunch.Apply(doc, cfg, cfg.PortByName(engineName), owned)
	if !cfg.SharedSaves {
		doc.PortSaveDirs(engineName, cfg.SaveDir, filepath.Join(cfg.LibraryDir, "saves"), owned)
	}
}
