package quake

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func program(t *testing.T, p, body string) string {
	t.Helper()
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// vkQuake2 as built from source (a folder with a program named quake2) and as Arch installs it
// (/usr/bin/vkquake2, a link into its folder).
func TestVkQuake2IsFoundAndStarted(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "opt", "vkquake2")
	exe := program(t, filepath.Join(dir, "quake2"), "x /vkQuake2/%s/save/ x")
	program(t, filepath.Join(dir, "ref_vk.so"), "x")
	program(t, filepath.Join(dir, "baseq2", "gamex64.so"), "x")
	bin := filepath.Join(home, "usr", "bin")
	os.MkdirAll(bin, 0o755)
	link := filepath.Join(bin, "vkquake2")
	if err := os.Symlink(exe, link); err != nil {
		t.Fatal(err)
	}
	// Yamagi with its own Vulkan renderer beside it stays Yamagi.
	ydir := filepath.Join(home, "Games", "yq2")
	yamagi := program(t, filepath.Join(ydir, "quake2"), "x")
	program(t, filepath.Join(ydir, "ref_vk.so"), "x")
	program(t, filepath.Join(ydir, "baseq2", "game.so"), "x")

	ports := Quake2.ScanPorts(home, []string{bin}, nil)
	if len(ports) != 2 || ports[0].Name != "Yamagi Quake II" || ports[0].Path != yamagi || ports[1] != (Port{Name: VkQuake2, Path: link}) {
		t.Fatalf("ports = %+v", ports)
	}
	if p := Quake2.PortFromPath(exe); p.Name != VkQuake2 {
		t.Fatalf("chosen by hand = %+v", p)
	}
	if (Port{Name: "Yamagi Quake II", Path: yamagi}).IsVkQuake2() || !(Port{Name: "Yamagi Quake II", Path: exe}).IsVkQuake2() {
		t.Fatal("a port saved under another name is told by its program")
	}

	base := filepath.Join(home, "steam common", "Quake 2")
	os.MkdirAll(filepath.Join(base, "sltrship"), 0o755)
	l := Launch{Spec: &Quake2, BaseDir: base, Gamedir: "sltrship", StartMap: "slot1"}
	for _, p := range []Port{{Name: VkQuake2, Path: link}, {Name: "vkquake2", Path: link}, {Name: "quake2", Path: exe}} {
		cmd, err := l.Command(p)
		if err != nil || cmd.Dir != base {
			t.Fatalf("command = %+v %v", cmd, err)
		}
		if got := strings.Join(cmd.Args[1:], " "); got != "+set vk_vsync 1 +set cddir ../../opt/vkquake2 +set game sltrship +map slot1" {
			t.Fatalf("%s args = %s", p.Name, got)
		}
	}
	// The game data was copied into the port's own folder.
	if got := (Launch{Spec: &Quake2, BaseDir: dir, Gamedir: "m"}).ArgsFor(Port{Name: VkQuake2, Path: link}); strings.Join(got, " ") != "+set vk_vsync 1 +set game m" {
		t.Fatalf("own folder args = %v", got)
	}

	gd := filepath.Join(base, "sltrship")
	t.Setenv("XDG_DATA_HOME", "")
	if got := VkQuake2SaveDir(Port{Path: link}, home, gd, "sltrship"); got != filepath.Join(home, ".local/share/vkQuake2/sltrship/save") {
		t.Fatalf("Arch saves = %s", got)
	}
	if got := VkQuake2SaveDir(Port{Path: yamagi}, home, gd, "sltrship"); got != filepath.Join(gd, "save") {
		t.Fatalf("unpatched saves = %s", got)
	}
}

// Compilation Center's AppImage goes to the folder in $VKQUAKE2_DATA and puts links there: never
// into the Quake II folder.
func TestVkQuake2AppImage(t *testing.T) {
	home := t.TempDir()
	exe := program(t, filepath.Join(home, "Applications", "fps-bridge", "vkquake2.AppImage"), "x")
	for _, name := range []string{"vkQuake2", "vkquake2.AppImage", "vkQuake2-1.5.10-2-gb987602.2-x86_64.AppImage"} {
		if q1, q2 := Quake1.KnownPort(name), Quake2.KnownPort(name); q1 != "" || q2 != VkQuake2 {
			t.Errorf("%s is %q for Quake, %q for Quake II", name, q1, q2)
		}
	}
	for _, name := range []string{"vkquake", "vkquake-1.38.0-x86_64.AppImage", "vkQuake_2.0"} {
		if q1 := Quake1.KnownPort(name); q1 != "vkQuake" {
			t.Errorf("%s is %q for Quake", name, q1)
		}
	}

	base := filepath.Join(home, "steam common", "Quake 2")
	l := Launch{Spec: &Quake2, BaseDir: base, Gamedir: "sltrship", StartMap: "slot1", LinkDir: filepath.Join(home, "data", "vkquake2")}
	p := Port{Name: VkQuake2, Path: exe}
	if _, err := l.Command(p); err == nil || !strings.Contains(err.Error(), "pak0.pak") {
		t.Fatalf("without game data: %v", err)
	}
	touchFile(t, filepath.Join(base, "baseq2", "PAK0.PAK"))
	for i := 0; i < 2; i++ {
		cmd, err := l.Command(p)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(cmd.Args[1:], " "); got != `+set vk_vsync 1 +set basedir "../../steam common/Quake 2" +set cddir . +set game sltrship +map slot1` {
			t.Fatalf("args = %s", got)
		}
		if got := cmd.Env[len(cmd.Env)-1]; got != "VKQUAKE2_DATA="+l.LinkDir {
			t.Fatalf("env = %s", got)
		}
	}
	if to, _ := os.Readlink(filepath.Join(l.LinkDir, "baseq2", "pak0.pak")); to != filepath.Join(base, "baseq2", "PAK0.PAK") {
		t.Fatalf("pak0 link = %q", to)
	}
	if es, _ := os.ReadDir(filepath.Join(base, "baseq2")); len(es) != 1 {
		t.Fatalf("baseq2 was written to: %v", es)
	}
}

func TestNumberPaks(t *testing.T) {
	gd := t.TempDir()
	touchFile(t, filepath.Join(gd, "pak0.pak"))
	touchFile(t, filepath.Join(gd, "zer0.pak"))
	touchFile(t, filepath.Join(gd, "extra.pak"))
	list := func() string {
		es, _ := os.ReadDir(gd)
		out := ""
		for _, e := range es {
			to, _ := os.Readlink(filepath.Join(gd, e.Name()))
			out += e.Name() + ">" + to + " "
		}
		return out
	}
	for i := 0; i < 2; i++ { // the second time changes nothing
		if err := NumberPaks(gd); err != nil {
			t.Fatal(err)
		}
		if got := list(); got != "extra.pak> pak0.pak> pak1.pak>extra.pak pak2.pak>zer0.pak zer0.pak> " {
			t.Fatalf("links = %s", got)
		}
	}
	os.Remove(filepath.Join(gd, "zer0.pak"))
	if err := NumberPaks(gd); err != nil || strings.Contains(list(), "zer0") {
		t.Fatalf("stale link kept: %s %v", list(), err)
	}
	touchFile(t, filepath.Join(gd, "pak9.pak"))
	touchFile(t, filepath.Join(gd, "late.pak"))
	if err := NumberPaks(gd); err == nil || !strings.Contains(err.Error(), "late.pak") {
		t.Fatalf("no number left: %v", err)
	}
}

func q2bsp(entities string) []byte {
	b := make([]byte, 160)
	copy(b, "IBSP")
	b[4] = 38
	binary.LittleEndian.PutUint32(b[8:], 160)
	binary.LittleEndian.PutUint32(b[12:], uint32(len(entities)))
	return append(b, entities...)
}

func q2pak(files map[string][]byte) []byte {
	b, dir := []byte("PACK\x00\x00\x00\x00\x00\x00\x00\x00"), []byte{}
	for name, data := range files {
		e := make([]byte, 64)
		copy(e, name)
		binary.LittleEndian.PutUint32(e[56:], uint32(len(b)))
		binary.LittleEndian.PutUint32(e[60:], uint32(len(data)))
		b, dir = append(b, data...), append(dir, e...)
	}
	binary.LittleEndian.PutUint32(b[4:], uint32(len(b)))
	binary.LittleEndian.PutUint32(b[8:], uint32(len(dir)))
	return append(b, dir...)
}

func TestQuake2StartMap(t *testing.T) {
	const start = "{\n\"classname\" \"info_player_start\"\n}\n"
	exit := func(to string) string {
		return "{\n\"map\" \"" + to + "\"\n\"classname\" \"target_changelevel\"\n}\n"
	}
	for _, c := range []struct {
		name  string
		pak   map[string]string
		loose map[string]string
		want  string
	}{
		{"one map", nil, map[string]string{"solo": ""}, "solo"},
		// Slaughtership: slot2 restarts itself.
		{"two levels", map[string]string{"slot1": start + exit("slot2"), "slot2": start + exit("slot2") + exit("*end.pcx")}, nil, "slot1"},
		// Zer0 Signal: resist and immola lead back and forth, process ends it.
		{"back and forth", map[string]string{
			"resist":  start + exit("immola$ps2"),
			"immola":  "{\n\"targetname\" \"ps2\"\n\"classname\" \"info_player_start\"\n}\n" + exit("resist$ps1") + exit("process"),
			"process": start + exit("victory.pcx")}, nil, "resist"},
		{"end of a unit", map[string]string{"a": start + exit("*film.cin+b")}, map[string]string{"b": start}, "a"},
		{"not clear", map[string]string{"a": start, "b": start}, nil, ""},
		{"nothing", nil, nil, ""},
	} {
		gd := t.TempDir()
		if c.pak != nil {
			files := map[string][]byte{"maps/not/this.bsp": q2bsp(start), "textures/x.wal": []byte("x")}
			for n, e := range c.pak {
				files["maps/"+n+".bsp"] = q2bsp(e)
			}
			os.WriteFile(filepath.Join(gd, "zer0.pak"), q2pak(files), 0o644)
		}
		for n, e := range c.loose {
			os.MkdirAll(filepath.Join(gd, "maps"), 0o755)
			os.WriteFile(filepath.Join(gd, "maps", n+".bsp"), q2bsp(e), 0o644)
		}
		if got := Quake2StartMap(gd); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// Damaged paks are ignored.
	gd := t.TempDir()
	os.WriteFile(filepath.Join(gd, "pak0.pak"), []byte("PACK\xff\xff\xff\xff\xff\xff\xff\xff"), 0o644)
	os.WriteFile(filepath.Join(gd, "pak1.pak"), q2pak(map[string][]byte{"maps/a.bsp": []byte("IBSP\x26\x00\x00\x00\xff\xff\xff\xff\xff\xff\xff\xff")}), 0o644)
	if got := Quake2StartMap(gd); got != "a" {
		t.Fatalf("damaged map = %q", got)
	}
	// The answer is remembered only for as long as the files are the same.
	os.WriteFile(filepath.Join(gd, "pak1.pak"), q2pak(map[string][]byte{"maps/other.bsp": []byte("IBSP")}), 0o644)
	if got := Quake2StartMap(gd); got != "other" {
		t.Fatalf("after an update = %q", got)
	}
}
