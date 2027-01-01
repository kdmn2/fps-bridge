// Package doomports finds and adds Doom source ports.
package doomports

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"fps-bridge/internal/config"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/runner"
)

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
	path = fsutil.Expand(strings.TrimSpace(path))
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
