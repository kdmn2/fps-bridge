package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"fps-bridge/internal/config"
	"fps-bridge/internal/fsutil"
	"fps-bridge/internal/portget"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/runner"
)

// PortOffer is a source port that can be downloaded, for one game.
type PortOffer struct {
	portget.File
	Game string // the game's page it belongs on
	Port string // the port's name in the bridge
	Path string // where it goes
	Have string // the version downloaded earlier, "" for none
	// Now is set when what is here is this very file; with Have set and Now not, it is an update.
	Now   bool
	Other string // the program the bridge uses for this port now, when it is not the downloaded one
}

// Update reports whether the port was downloaded earlier and there is a newer build.
func (o PortOffer) Update() bool { return o.Have != "" && !o.Now }

// gotPort is what is remembered about a downloaded port.
type gotPort struct {
	Version string    `json:"version"`
	SHA256  string    `json:"sha256"`
	At      time.Time `json:"at"`
}

func gotFile() string { return filepath.Join(config.DataDir(), "ports.json") }

// gotPorts are the downloaded ports by file name.
func gotPorts() map[string]gotPort {
	out := map[string]gotPort{}
	if data, err := os.ReadFile(gotFile()); err == nil {
		_ = json.Unmarshal(data, &out) // unreadable: the next download writes it anew
	}
	if out == nil {
		out = map[string]gotPort{}
	}
	return out
}

func portsDir() string { return filepath.Join(fsutil.Home(), fsutil.PortsFolder) }

// PortOffers lists the ports on offer that the bridge can start, by game and name.
func (c *Controller) PortOffers(ctx context.Context) ([]PortOffer, error) {
	files, err := portget.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []PortOffer
	for _, f := range files {
		o := PortOffer{File: f, Path: filepath.Join(portsDir(), strings.ToLower(f.Name)+".AppImage")}
		for _, g := range config.AllGames {
			spec := quake.SpecFor(g)
			if g == config.GameBuild {
				spec = &quake.BuildPorts
			}
			if spec != nil {
				o.Port = spec.KnownPort(f.Name)
			} else if p, ok := runner.KnownPort("", f.Name); ok && g == config.GameDoom {
				o.Port = p.Name
			}
			if o.Port != "" {
				o.Game = g
				break
			}
		}
		if o.Port != "" {
			out = append(out, o)
		}
	}
	order := func(o PortOffer) string {
		return strconv.Itoa(slices.Index(config.AllGames, o.Game)) + strings.ToLower(o.Port)
	}
	sort.SliceStable(out, func(i, j int) bool { return order(out[i]) < order(out[j]) })
	return c.Compare(out), nil
}

// Compare fills in what is on this device for each offer.
func (c *Controller) Compare(offers []PortOffer) []PortOffer {
	cfg, got := c.Config().Clone(), gotPorts()
	out := append([]PortOffer(nil), offers...)
	for i := range out {
		o := &out[i]
		o.Have, o.Now, o.Other = "", false, ""
		if runner.ProgramProblem(o.Path) == "" {
			g, known := got[filepath.Base(o.Path)]
			o.Have, o.Now = "unknown version", known && g.SHA256 == o.SHA256
			if known {
				o.Have = g.Version
			}
		}
		if p := portPath(&cfg, o.Game, o.Port); p != nil && *p != o.Path && runner.ProgramProblem(*p) == "" {
			o.Other = *p
		}
	}
	return out
}

// portPath is the program of the game's port in the settings, nil when it is not listed. A Flatpak
// is a port of its own.
func portPath(cfg *config.Config, game, name string) *string {
	if game == config.GameDoom {
		if p := cfg.PortByName(name); p != nil {
			return &p.Path
		}
		return nil
	}
	ps := cfg.Settings(game).Ports
	for i := range ps {
		if ps[i].Flatpak == "" && strings.EqualFold(ps[i].Name, name) {
			return &ps[i].Path
		}
	}
	return nil
}

// GetPort downloads the port (only what differs from what is here) and makes the bridge use it. A
// program of the same port found elsewhere is left alone; its settings go with the port.
func (c *Controller) GetPort(ctx context.Context, o PortOffer, progress portget.Progress) (portget.Stats, error) {
	seeds := []string{o.Path} // the old version first: it has the most in common
	others, _ := filepath.Glob(filepath.Join(portsDir(), "*.AppImage"))
	for _, p := range others {
		if p != o.Path {
			seeds = append(seeds, p)
		}
	}
	if !fsutil.Exists(o.Path) {
		seeds = seeds[1:]
	}
	st, err := portget.Download(ctx, o.File, o.Path, seeds, progress)
	if err != nil {
		return st, err
	}
	got := gotPorts()
	got[filepath.Base(o.Path)] = gotPort{Version: o.Version, SHA256: o.SHA256, At: time.Now().UTC()}
	data, err := json.MarshalIndent(got, "", "  ")
	if err == nil {
		err = os.MkdirAll(config.DataDir(), 0o755)
	}
	if err == nil {
		err = fsutil.WriteFileAtomic(gotFile(), data, 0o644)
	}
	return st, errors.Join(err, c.usePort(o))
}

// usePort lists the downloaded program as the game's port.
func (c *Controller) usePort(o PortOffer) error {
	return c.Update(func(n *config.Config) {
		if p := portPath(n, o.Game, o.Port); p != nil {
			was := quake.Port{Name: o.Port, Path: *p}.Label()
			*p = o.Path
			if gs := n.Settings(o.Game); o.Game != config.GameDoom && gs.Port == was {
				gs.Port = quake.Port{Name: o.Port, Path: o.Path}.Label() // still the chosen one
			}
			return
		}
		if o.Game == config.GameDoom {
			p, _ := runner.KnownPort(fsutil.Home(), o.Name)
			n.Ports = append(n.Ports, config.Port{Name: p.Name, Path: o.Path, Family: p.Family, ConfigDir: p.ConfigDir})
			return
		}
		gs := n.Settings(o.Game)
		gs.Ports = append(gs.Ports, quake.Port{Name: o.Port, Path: o.Path})
	})
}
