package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"fps-bridge/internal/fsutil"
)

// PortRef names a source port: its key (config.Slug of its name), and its label on this device to
// tell two builds of the same port apart.
type PortRef struct {
	Key   string `json:"key"`
	Label string `json:"label,omitempty"`
}

// MapPort is the source port of one map, mod or game on this device.
type MapPort struct {
	// First is the port it was first played with. It stays with it, as the map's saves do, whatever
	// the game's port is later.
	First *PortRef `json:"first,omitempty"`
	// Chosen is the port the player picked for it.
	Chosen *PortRef `json:"chosen,omitempty"`
}

// They have a file of their own: a sync writes the state as it read it, which may be long ago, and
// the window, the web page and "play" are separate processes.
func mapPortsFile(dir string) string { return filepath.Join(dir, "map-ports.json") }

func mapPortKey(game, id string) string { return game + "|" + id }

// MapPort is what is known about the port of a package (id "" = the game itself).
func (s *State) MapPort(game, id string) MapPort { return s.mapPorts[mapPortKey(game, id)] }

func loadMapPorts(dir string) (map[string]MapPort, error) {
	out := map[string]MapPort{}
	data, err := os.ReadFile(mapPortsFile(dir))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal(data, &out)
}

// ChangeMapPort changes what is kept about the port of one package, in the file and in s.
func (s *State) ChangeMapPort(game, id string, fn func(*MapPort)) error {
	return s.changeMapPorts(func(all map[string]MapPort) {
		k := mapPortKey(game, id)
		p := all[k]
		fn(&p)
		if p.First == nil && p.Chosen == nil {
			delete(all, k)
		} else {
			all[k] = p
		}
	})
}

func (s *State) changeMapPorts(fn func(map[string]MapPort)) error {
	dir := filepath.Dir(s.path)
	all, err := loadMapPorts(dir)
	if err != nil {
		return err
	}
	fn(all)
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := fsutil.WriteFileAtomic(mapPortsFile(dir), data, 0o644); err != nil {
		return err
	}
	s.mapPorts = all
	return nil
}

// SeedMapPorts starts the record, when there is none yet, with the ports of maps played before it
// was kept. seed is asked only then, and adds to it.
func (s *State) SeedMapPorts(seed func(first func(game, id string, p PortRef))) error {
	if fsutil.Exists(mapPortsFile(filepath.Dir(s.path))) {
		return nil
	}
	return s.changeMapPorts(func(all map[string]MapPort) {
		seed(func(game, id string, p PortRef) { all[mapPortKey(game, id)] = MapPort{First: &p} })
	})
}

// WithoutChoice is s as it would be had the player chosen no port for the package. It is for
// looking only.
func (s *State) WithoutChoice(game, id string) *State {
	c := *s
	c.mapPorts = map[string]MapPort{mapPortKey(game, id): {First: s.MapPort(game, id).First}}
	return &c
}
