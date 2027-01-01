package state

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A state file of v0.29, with its Doom maps as presets for couch-doom.
func TestOldPresetsAreRead(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "state.json"), []byte(`{"selected":["c1"],"groups":["Classics"],"packages":{
"a":{"title":"Kept","release_id":"r1","desc_key":"a.wad","dirs":["/l/r1"],"preset":{"name":"Other","selected_IWAD":"/i/D2.WAD",
  "selected_mappacks":["/l/a.wad","/l/b.wad"],"mods":[{"path":"/l/m.pk3","checked":true},{"path":"/l/off.pk3","checked":false}]}},
"b":{"release_id":"r2","preset":{"name":"From the preset","load_maps_after_mods":true,"selected_IWAD":"/i/D.WAD",
  "selected_mappacks":[{"path":"/l/map.wad","checked":true}],"mods":[{"path":"/l/first.pk3"}]}}}}`), 0o644)
	for range 2 { // the second time as it was written by the first
		s, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		a, b := s.Packages["a"], s.Packages["b"]
		if a.Title != "Kept" || a.IWAD != "/i/D2.WAD" || !slices.Equal(a.Files, []string{"/l/a.wad", "/l/b.wad", "/l/m.pk3"}) || a.ReleaseID != "r1" {
			t.Errorf("a: %+v", a)
		}
		if b.Title != "From the preset" || !slices.Equal(b.Files, []string{"/l/first.pk3", "/l/map.wad"}) {
			t.Errorf("b: %+v", b)
		}
		if !slices.Equal(s.CouchDoomKeys, []string{"a.wad"}) || !slices.Equal(s.Groups, []string{"Classics"}) {
			t.Errorf("%v %v", s.CouchDoomKeys, s.Groups)
		}
		if err := s.Save(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMapPorts(t *testing.T) {
	dir := t.TempDir()
	s, _ := Load(dir)
	n := 0
	seed := func(first func(string, string, PortRef)) { n++; first("quake", "p", PortRef{Key: "ironwail"}) }
	for range 2 {
		if err := s.SeedMapPorts(seed); err != nil {
			t.Fatal(err)
		}
	}
	other, _ := Load(dir) // another process with its own, older view
	if err := s.ChangeMapPort("quake", "p", func(m *MapPort) { m.Chosen = &PortRef{Key: "vkquake"} }); err != nil {
		t.Fatal(err)
	}
	if err := other.ChangeMapPort("doom", "d", func(m *MapPort) { m.First = &PortRef{Key: "uzdoom"} }); err != nil {
		t.Fatal(err)
	}
	s.Save() // does not touch them
	got, _ := Load(dir)
	if p := got.MapPort("quake", "p"); n != 1 || p.First.Key != "ironwail" || p.Chosen.Key != "vkquake" || got.MapPort("doom", "d").First.Key != "uzdoom" {
		t.Errorf("%d %+v", n, got.mapPorts)
	}
	if w := got.WithoutChoice("quake", "p").MapPort("quake", "p"); w.Chosen != nil || w.First == nil || got.MapPort("quake", "p").Chosen == nil {
		t.Errorf("%+v", w)
	}
}
