package config

import (
	"sort"
	"strings"

	"fps-bridge/internal/quake"
	"fps-bridge/internal/runner"
)

// Doom's settings are the config's top-level fields (they predate the other games). doomSettings shows
// them the way the other games' are, so choosing and starting a port works the same for all.

// DoomView is p as the other games' ports are: with its name for people.
func (p Port) DoomView() quake.Port {
	return quake.Port{Name: runner.Title(p.Name), Path: p.Path, Gyro: p.Gyro}
}

func (c Config) doomSettings() Quake {
	ps := append([]Port(nil), c.Ports...)
	sort.SliceStable(ps, func(i, j int) bool { return runner.Rank(ps[i].Name) < runner.Rank(ps[j].Name) })
	out := Quake{BaseDir: c.IWADDir, Args: c.Launch.Args}
	for _, p := range ps {
		v := p.DoomView()
		out.Ports = append(out.Ports, v)
		if e := strings.TrimSpace(c.Engine); e != "" && (strings.EqualFold(e, p.Name) || strings.EqualFold(e, v.Name) || strings.EqualFold(e, runner.EngineID(p.Name))) {
			out.Port = v.Label()
		}
	}
	return out
}

// DoomPort is the configured port that v shows, nil when it is gone.
func (c *Config) DoomPort(v quake.Port) *Port {
	for i := range c.Ports {
		if p := &c.Ports[i]; p.Path == v.Path && runner.Title(p.Name) == v.Name {
			return p
		}
	}
	return nil
}
