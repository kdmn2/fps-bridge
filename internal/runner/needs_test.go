package runner

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func wad(lumps ...string) []byte {
	var data, dir bytes.Buffer
	for i := 0; i < len(lumps); i += 2 {
		binary.Write(&dir, binary.LittleEndian, [2]uint32{uint32(12 + data.Len()), uint32(len(lumps[i+1]))})
		name := [8]byte{}
		copy(name[:], lumps[i])
		dir.Write(name[:])
		data.WriteString(lumps[i+1])
	}
	out := bytes.NewBufferString("PWAD")
	binary.Write(out, binary.LittleEndian, [2]uint32{uint32(len(lumps) / 2), uint32(12 + data.Len())})
	out.Write(data.Bytes())
	out.Write(dir.Bytes())
	return out.Bytes()
}

func pk3(t *testing.T, files map[string]string) []byte {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for n, s := range files {
		w, err := z.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(s))
	}
	z.Close()
	return b.Bytes()
}

func TestNeedsZDoom(t *testing.T) {
	script := strings.Repeat("x", 100)
	for name, c := range map[string]struct {
		data []byte
		want bool
	}{
		"plain.wad":    {wad("MAP01", "", "THINGS", "x"), false},
		"hexen.wad":    {wad("MAP01", "", "BEHAVIOR", "ACS\x00"), false}, // an empty script
		"acs.wad":      {wad("MAP01", "", "BEHAVIOR", script), true},
		"zs.wad":       {wad("ZSCRIPT", "x"), true},
		"dec.wad":      {wad("DECORATE", "x"), true},
		"both.wad":     {wad("DECORATE", "x", "DEHACKED", "x"), false}, // made for both kinds
		"udmf.wad":     {wad("MAP01", "", "TEXTMAP", `namespace = "ZDoom";`), true},
		"udmfdoom.wad": {wad("MAP01", "", "TEXTMAP", `namespace="doom";`), false},
		"zs.pk3":       {pk3(t, map[string]string{"zscript.zs": "x"}), true},
		"tex.pk3":      {pk3(t, map[string]string{"textures/a.png": "x", "docs/decorate.txt": "x"}), false},
		"inner.pk3":    {pk3(t, map[string]string{"maps/map01.wad": string(wad("MAP01", "", "BEHAVIOR", script))}), true},
		"broken.wad":   {[]byte("PWAD\xff\xff\xff\xff\xff\xff\xff\xff"), false},
		"short.wad":    {[]byte("PW"), false},
	} {
		f := filepath.Join(t.TempDir(), name)
		os.WriteFile(f, c.data, 0o644)
		if got := NeedsZDoom([]string{f}, ""); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestPresetFilesKeepTheLoadOrder(t *testing.T) {
	p := NewPreset("n", "e", "i", []string{"m1", "m2"}, []string{"x"}, true)
	for range 2 { // as made, and as read back from the state
		iwad, files := PresetFiles(p)
		if iwad != "i" || strings.Join(files, " ") != "x m1 m2" {
			t.Errorf("%s %v", iwad, files)
		}
		b, _ := json.Marshal(p)
		p = nil
		json.Unmarshal(b, &p)
	}
	p["load_maps_after_mods"] = false
	if _, files := PresetFiles(p); strings.Join(files, " ") != "m1 m2 x" {
		t.Errorf("%v", files)
	}
}
