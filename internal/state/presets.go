package state

import "encoding/json"

// Up to v0.29 a Doom map was kept as a preset in DoomRunner's format, which couch-doom read too.

// oldState are the parts of such a state file that are read one last time.
type oldState struct {
	Packages map[string]struct {
		Preset  map[string]any `json:"preset"`
		DescKey string         `json:"desc_key"`
	} `json:"packages"`
}

// fromPresets fills in the packages that only have a preset, and notes what the bridge wrote about
// them in couch-doom's files.
func (s *State) fromPresets(data []byte) error {
	var old oldState
	if err := json.Unmarshal(data, &old); err != nil {
		return err
	}
	for id, o := range old.Packages {
		p := s.Packages[id]
		if o.Preset != nil && len(p.Files) == 0 {
			p.IWAD, p.Files = presetFiles(o.Preset)
			if p.Title == "" {
				p.Title = text(o.Preset, "name")
			}
			s.Packages[id] = p
		}
		if o.DescKey != "" {
			s.CouchDoomKeys = append(s.CouchDoomKeys, o.DescKey)
		}
	}
	return nil
}

func text(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// presetFiles are a preset's IWAD and its files in load order.
func presetFiles(preset map[string]any) (iwad string, files []string) {
	list := func(key string) (out []string) {
		all, _ := preset[key].([]any)
		for _, v := range all {
			switch v := v.(type) {
			case string:
				out = append(out, v)
			case map[string]any:
				if on, ok := v["checked"].(bool); (!ok || on) && text(v, "path") != "" {
					out = append(out, text(v, "path"))
				}
			}
		}
		return out
	}
	maps, mods := list("selected_mappacks"), list("mods")
	if after, _ := preset["load_maps_after_mods"].(bool); after {
		return text(preset, "selected_IWAD"), append(mods, maps...)
	}
	return text(preset, "selected_IWAD"), append(maps, mods...)
}
