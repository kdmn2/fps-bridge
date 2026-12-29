package quake

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// VkQuake2 is the port name of vkQuake2 (https://github.com/kondrak/vkQuake2). It is close to the
// original Quake II 3.21 and needs more care than the other ports (all checked in its source):
//   - it loads its game library from "<current folder>/<search path>/gamex64.so", and only its own
//     folder has one, so it runs in the Quake II folder with its own folder as cddir, relative;
//   - "+set" takes no value with a space, as in Steam's "Quake 2" (hence the relative path);
//   - it reads pak0.pak to pak9.pak only (see NumberPaks);
//   - the AppImage built by Compilation Center starts in a folder of its own (see linksVkQuake2);
//   - without vsync it crashes on the first frames ("Received signal 11") with Mesa drivers: it
//     has room for 3 swapchain images and Mesa makes 4 for that mode (1.5.10 and later sources,
//     vk_renderFinishedSemaphores). With vsync Mesa makes 3.
const VkQuake2 = "vkQuake2"

// IsVkQuake2 reports whether the port is vkQuake2, whatever name it was saved under: its program
// is called quake2, like Yamagi's in some builds, and is told apart by the folder it lies in.
func (p Port) IsVkQuake2() bool {
	if p.Path == "" {
		return false
	}
	return strings.EqualFold(p.Name, VkQuake2) || looksLikeVkQuake2(p.Path)
}

func looksLikeVkQuake2(program string) bool {
	if strings.HasPrefix(strings.ToLower(filepath.Base(program)), "vkquake2") {
		return true
	}
	real := realPath(program)
	if !strings.HasPrefix(strings.ToLower(filepath.Base(real)), "quake2") {
		return false
	}
	dir := filepath.Dir(real)
	// Yamagi's game library is baseq2/game.so.
	m, _ := filepath.Glob(filepath.Join(globEscape(dir), "baseq2", "game?*.so"))
	return len(m) > 0 && fileExists(filepath.Join(dir, "ref_vk.so"))
}

func globEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(s)
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// realPath resolves symlinks (/usr/bin/vkquake2 leads to /opt/vkquake2/quake2).
func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// vkQuake2Args puts the port's own folder second in the search path; the Quake II folder is the
// current folder (see Launch.Command), which is its default basedir. The user's extra arguments
// come later, so they can turn vsync off again.
func vkQuake2Args(p Port, l Launch) []string {
	args := []string{"+set", "vk_vsync", "1"}
	if l.linksVkQuake2(p) {
		rel, err := filepath.Rel(realPath(l.LinkDir), realPath(l.BaseDir))
		if err != nil {
			rel = l.BaseDir
		}
		return append(args, "+set", "basedir", quoted(rel), "+set", "cddir", ".")
	}
	rel, err := filepath.Rel(realPath(l.BaseDir), filepath.Dir(realPath(p.Path)))
	if err != nil || rel == "." {
		return args // the game data was put into the port's own folder
	}
	return append(args, "+set", "cddir", quoted(rel))
}

// inFolder is the entry of dir called name in any spelling, "" for none.
func inFolder(dir, name string) string {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.EqualFold(e.Name(), name) {
			return filepath.Join(dir, e.Name())
		}
	}
	return ""
}

func quoted(s string) string {
	if strings.ContainsAny(s, " \t") {
		return `"` + s + `"`
	}
	return s
}

// linksVkQuake2 reports whether p is Compilation Center's vkQuake2 AppImage. Its start script
// ignores the current folder: it goes to $VKQUAKE2_DATA (else ~/.config/vkquake), puts links to
// the game libraries there (baseq2/gamex64.so and the mission packs') and wants a baseq2/pak0.pak.
// Given the Quake II folder it would write into baseq2, so it gets a folder of the bridge's own
// (Launch.LinkDir) as cddir, and the Quake II folder as basedir, where the port also writes its
// saves and settings. basedir is relative because a mod's own gamex64.so is looked for at
// "<current folder>/<basedir>/<mod>".
func (l Launch) linksVkQuake2(p Port) bool {
	return l.LinkDir != "" && p.IsVkQuake2() && strings.HasSuffix(strings.ToLower(p.Path), ".appimage")
}

// linkVkQuake2 makes dir ready for the AppImage: a link to the pak0.pak of baseDir.
func linkVkQuake2(dir, baseDir string) error {
	pak := inFolder(inFolder(baseDir, "baseq2"), "pak0.pak")
	if pak == "" {
		return errors.New("no baseq2/pak0.pak in " + baseDir)
	}
	if err := os.MkdirAll(filepath.Join(dir, "baseq2"), 0o755); err != nil {
		return err
	}
	link := filepath.Join(dir, "baseq2", "pak0.pak")
	if to, err := os.Readlink(link); err == nil && to == pak {
		return nil
	}
	if err := os.Remove(link); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Symlink(pak, link)
}

// VkQuake2SaveDir is where the port keeps the saves of the game folder gd (named gamedir). The
// Arch package is patched to use $XDG_DATA_HOME/vkQuake2/<gamedir>/save; the original writes into
// the game folder. The patched program holds that path as text.
func VkQuake2SaveDir(p Port, home, gd, gamedir string) string {
	if programHas(realPath(p.Path), []byte("/vkQuake2/%s/save/")) {
		data := os.Getenv("XDG_DATA_HOME")
		if data == "" {
			data = filepath.Join(home, ".local", "share")
		}
		return filepath.Join(data, "vkQuake2", gamedir, "save")
	}
	return filepath.Join(gd, "save")
}

func programHas(program string, text []byte) bool {
	f, err := os.Open(program)
	if err != nil {
		return false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 64<<20))
	return err == nil && bytes.Contains(b, text)
}

var numberedPak = regexp.MustCompile(`^pak([0-9])\.pak$`)

// NumberPaks makes the mod's paks with other names (zer0.pak) readable by ports that load
// pak0.pak to pak9.pak only: each gets a pakN.pak symlink beside it, numbered after the ones
// there. Links are reused, and those whose pak is gone are removed. Only call it on a folder the
// bridge installed. quakeinstall.Remove removes the links with the paks.
func NumberPaks(gd string) error {
	entries, err := os.ReadDir(gd)
	if err != nil {
		return err
	}
	next := 0
	linked := map[string]bool{}
	var odd []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.EqualFold(filepath.Ext(name), ".pak") {
			continue
		}
		m := numberedPak.FindStringSubmatch(name)
		if m == nil {
			odd = append(odd, name)
			continue
		}
		if e.Type()&os.ModeSymlink != 0 {
			to, err := os.Readlink(filepath.Join(gd, name))
			if err == nil && !fileExists(filepath.Join(gd, name)) {
				os.Remove(filepath.Join(gd, name))
				continue
			}
			linked[to] = true
		}
		if n := int(m[1][0]-'0') + 1; n > next {
			next = n
		}
	}
	sort.Slice(odd, func(i, j int) bool { return strings.ToLower(odd[i]) < strings.ToLower(odd[j]) })
	for _, name := range odd {
		if linked[name] {
			continue
		}
		if next > 9 {
			return fmt.Errorf("%s cannot be loaded: the port reads pak0.pak to pak9.pak only, and those are taken", name)
		}
		if err := os.Symlink(name, filepath.Join(gd, fmt.Sprintf("pak%d.pak", next))); err != nil {
			return fmt.Errorf("%s cannot be loaded: the port reads pak0.pak to pak9.pak only: %w", name, err)
		}
		next++
	}
	return nil
}
