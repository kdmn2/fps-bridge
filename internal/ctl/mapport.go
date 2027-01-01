package ctl

import (
	"errors"
	"fmt"
	"time"

	"fps-bridge/internal/build"
	"fps-bridge/internal/config"
	"fps-bridge/internal/playlog"
	"fps-bridge/internal/quake"
	"fps-bridge/internal/runner"
	"fps-bridge/internal/state"
)

// Which port starts a map: the one the player chose for it, else the one the server names for it,
// else the one it was first played with (its saves are that port's), else the game's.

func portTitle(game, key string) string {
	if game == config.GameDoom {
		return runner.Title(key)
	}
	return quake.PortName(game, key)
}

func refOf(p *quake.Port) *state.PortRef {
	return &state.PortRef{Key: config.Slug(p.Name), Label: p.Label()}
}

// here is the port a record means, nil when this device does not have it (any more).
func here(cfg config.Config, game string, r *state.PortRef) *quake.Port {
	if r == nil {
		return nil
	}
	ps := cfg.For(game).Ports
	for i := range ps {
		if ps[i].Label() == r.Label && ps[i].Problem() == "" {
			return &ps[i]
		}
	}
	return cfg.PortByKey(game, r.Key)
}

// settledPort is the port package id of game starts with, whatever the game's port is; nil when
// nothing says so. wants is the server's for it (a port key); ports that do not run it are passed
// over. chosen: by the player. note says what the player may want to know.
func settledPort(cfg config.Config, st *state.State, game, id, wants string, runs func(*quake.Port) bool) (p *quake.Port, chosen bool, note string) {
	rec := st.MapPort(game, id)
	if rec.Chosen != nil {
		if p = here(cfg, game, rec.Chosen); p != nil && runs(p) {
			return p, true, ""
		} else if p == nil {
			note = "you chose " + portTitle(game, rec.Chosen.Key) + " for it, which is not on this device"
		}
	}
	if p = cfg.PortByKey(game, wants); p != nil && runs(p) {
		return p, false, note
	}
	if note == "" && wants != "" && p == nil {
		note = "made for " + portTitle(game, wants) + ", which is not on this device"
	}
	if p = here(cfg, game, rec.First); p != nil && runs(p) {
		return p, false, note
	}
	if note == "" && rec.First != nil && p == nil {
		note = "played with " + portTitle(game, rec.First.Key) + " so far, which is not on this device"
	}
	return nil, false, note
}

func anyPort(*quake.Port) bool { return true }

// portOf is the port that "play --game <game> --mod <mod>" starts, with the package's id. portID is
// one asked for by name, "" for none.
func portOf(cfg config.Config, st *state.State, game, mod, portID string) (id string, p *quake.Port, note string, err error) {
	switch game {
	case config.GameDoom:
		m, err := FindDoomMod(st, mod)
		if err != nil {
			return "", nil, "", err
		}
		d, note, err := doomPort(cfg, st, m, portID)
		if err != nil {
			return m.PackageID, nil, note, err
		}
		v := d.DoomView()
		return m.PackageID, &v, note, nil
	case config.GameBuild:
		m, err := FindBuildMod(st, mod)
		if err != nil {
			return "", nil, "", err
		}
		g := build.GameBySlug(m.BaseGame)
		if g == nil {
			return m.PackageID, nil, "", fmt.Errorf("%s: unknown base game %q", m.Title, m.BaseGame)
		}
		p, note, err := buildModPort(cfg, st, g, m, portID)
		return m.PackageID, p, note, err
	}
	wants := ""
	if mod != "" {
		m, err := FindGameMod(st, game, cfg.For(game).BaseDir, mod)
		if err != nil {
			return "", nil, "", err
		}
		id, wants = m.PackageID, m.Port
	}
	p, note, err = modPort(cfg, st, game, id, wants, portID)
	return id, p, note, err
}

// longPlay is how long a game that ended with an error must have run to count as played.
const longPlay = time.Minute

// RememberPort is run, noting afterwards which port the map was first played with. One asked for by
// name (portID) is for that time only.
func RememberPort(cfg config.Config, st *state.State, game, mod, portID string, run func() error) func() error {
	return func() error {
		id, p, _, perr := portOf(cfg, st, game, mod, "")
		began := time.Now()
		err := run()
		if portID == "" && perr == nil && (err == nil || time.Since(began) >= longPlay) {
			_ = st.ChangeMapPort(game, id, func(m *state.MapPort) {
				if here(cfg, game, m.First) == nil {
					m.First = refOf(p)
				}
			})
		}
		return err
	}
}

// SeedMapPorts gives the maps played before ports were remembered the one they were last played with.
func SeedMapPorts() error {
	st, err := state.Load(config.DataDir())
	if err != nil {
		return err
	}
	return st.SeedMapPorts(func(first func(game, id string, p state.PortRef)) {
		for _, p := range playlog.Open(config.DataDir()).Plays() {
			if p.Failed && p.Seconds < int(longPlay/time.Second) || p.Port == "couch-doom" || p.Port == "couch-quake" || p.Port == "" {
				continue
			}
			if p.PackageID == "" && p.Title != config.GameTitle(p.Game) { // a package gone by then
				continue
			}
			first(p.Game, p.PackageID, state.PortRef{Key: config.Slug(p.Port)})
		}
	})
}

// PortChoice is what the player can choose from for one line of the Play list.
type PortChoice struct {
	Title  string
	Auto   string // the port it starts with when none is chosen, "" when none can
	Why    string // why that one
	Chosen string // label of the chosen port, "" = automatic
	Ports  []PortOption
}

// PortOption is a port on this device.
type PortOption struct {
	Label string
	Note  string // something to know about it with this map
	Off   bool   // it cannot run the map: Note says why
}

// PortChoice lists the ports for a Play entry.
func (c *Controller) PortChoice(game, id string) (PortChoice, error) {
	st, err := state.Load(config.DataDir())
	if err != nil {
		return PortChoice{}, err
	}
	return portChoice(c.Config(), st, game, id)
}

func portChoice(cfg config.Config, st *state.State, game, id string) (PortChoice, error) {
	out := PortChoice{Title: config.GameTitle(game)}
	wants := ""
	look := func(*quake.Port) (note string, off bool) { return "", false }
	switch {
	case game == config.GameDoom:
		m, err := FindDoomMod(st, id)
		if err != nil {
			return out, err
		}
		out.Title, wants = m.Title, m.Port
		g := runner.GameOfIWAD(m.IWAD)
		needs := runner.NeedsZDoom(m.Files, g.Engine)
		look = func(v *quake.Port) (string, bool) {
			p := cfg.DoomPort(*v)
			switch {
			case p == nil:
				return "not set up", true
			case !g.Plays(p.Name, p.Family) && g.OwnGame():
				return "does not play " + g.Title, true
			case !g.Plays(p.Name, p.Family), needs && !isZDoom(p):
				return "the map needs UZDoom or one of its kind", false
			}
			return "", false
		}
	case game == config.GameBuild:
		m, err := FindBuildMod(st, id)
		if err != nil {
			return out, err
		}
		out.Title, wants = m.Title, m.Port
		if g := build.GameBySlug(m.BaseGame); g != nil {
			look = func(p *quake.Port) (string, bool) {
				if !g.Runs(p.Name) {
					return "does not run " + g.Title, true
				}
				return "", false
			}
		}
	case id != "":
		m, err := FindGameMod(st, game, cfg.For(game).BaseDir, id)
		if err != nil {
			return out, err
		}
		out.Title, wants = m.Title, m.Port
	}
	rec := st.MapPort(game, id)
	first := here(cfg, game, rec.First)
	chosen := here(cfg, game, rec.Chosen)
	ps := cfg.For(game).Ports
	for i := range ps {
		p := &ps[i]
		if p.Problem() != "" {
			continue
		}
		o := PortOption{Label: p.Label()}
		o.Note, o.Off = look(p)
		if o.Note == "" && first != nil && first.Label() == o.Label {
			o.Note = "first played with this one"
		}
		if chosen != nil && chosen.Label() == o.Label && !o.Off {
			out.Chosen = o.Label
		}
		out.Ports = append(out.Ports, o)
	}
	if _, p, _, err := portOf(cfg, st.WithoutChoice(game, id), game, id, ""); err == nil {
		out.Auto = p.Label()
		switch {
		case wants != "" && config.Slug(p.Name) == wants:
			out.Why = "set for it on the server"
		case first != nil && first.Label() == out.Auto:
			out.Why = "first played with this one"
		}
	}
	return out, nil
}

// ChoosePort makes a Play entry start with the port labelled label from now on; "" leaves the
// choice to the bridge again.
func (c *Controller) ChoosePort(game, id, label string) error {
	st, err := state.Load(config.DataDir())
	if err != nil {
		return err
	}
	cfg := c.Config()
	ch, err := portChoice(cfg, st, game, id)
	if err != nil {
		return err
	}
	var ref *state.PortRef
	if label != "" {
		for _, o := range ch.Ports {
			if o.Label == label && o.Off {
				return errors.New(label + ": " + o.Note)
			} else if o.Label == label {
				ref = refOf(here(cfg, game, &state.PortRef{Label: label}))
			}
		}
		if ref == nil {
			return fmt.Errorf("%s is not on this device", label)
		}
	}
	return st.ChangeMapPort(game, id, func(m *state.MapPort) { m.Chosen = ref })
}

// Upgrade does, once, what a newer bridge has to change about what an older one left: it is called
// at every start. note is for the player.
func Upgrade(cfg *config.Config, cfgPath string) (note string, err error) {
	serr := SeedMapPorts()
	note, err = ForgetCouchDoom(cfg, cfgPath)
	return note, errors.Join(serr, err)
}
