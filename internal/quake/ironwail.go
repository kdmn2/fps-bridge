package quake

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

const maxProgramBytes = 64 << 20

var ironwailBuilds sync.Map // "path|size|time" -> ironwailBuild

type ironwailBuild struct{ userDir, known bool }

// IronwailUserDir reports whether this Ironwail build keeps saves and settings in
// ~/.ironwail/<gamedir> (compiled with DO_USERDIRS, as its Makefile does since after 0.8.2)
// instead of the gamedir; its Load menu lists only the folder it uses. known is false when the
// program does not tell: a wrapper script, a Flatpak, an unusual AppImage.
func (p Port) IronwailUserDir() (userDir, known bool) {
	if !p.IsIronwail() || p.Flatpak != "" || p.Path == "" {
		return false, false
	}
	info, err := os.Stat(p.Path)
	if err != nil || !info.Mode().IsRegular() {
		return false, false
	}
	key := fmt.Sprintf("%s|%d|%d", p.Path, info.Size(), info.ModTime().UnixNano())
	if b, ok := ironwailBuilds.Load(key); ok {
		return b.(ironwailBuild).userDir, b.(ironwailBuild).known
	}
	var b ironwailBuild
	if isAppImage(p.Path) {
		b = readIronwailAppImage(p.Path)
	} else {
		b = readIronwail(p.Path)
	}
	ironwailBuilds.Store(key, b)
	return b.userDir, b.known
}

// readIronwail looks for the texts only a build with (or without) its own user folder has.
func readIronwail(path string) ironwailBuild {
	f, err := os.Open(path)
	if err != nil {
		return ironwailBuild{}
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxProgramBytes))
	if err != nil || !bytes.HasPrefix(data, []byte("\x7fELF")) {
		return ironwailBuild{}
	}
	if bytes.Contains(data, []byte("Couldn't determine userspace directory")) {
		return ironwailBuild{userDir: true, known: true}
	}
	return ironwailBuild{known: bytes.Contains(data, []byte(".ironwail"))}
}

// isAppImage reports a type 2 AppImage, the kind that can unpack itself.
func isAppImage(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 11)
	_, err = io.ReadFull(f, head)
	return err == nil && bytes.HasPrefix(head, []byte("\x7fELF")) && string(head[8:]) == "AI\x02"
}

// readIronwailAppImage takes the program out of the AppImage (nothing in it is started).
func readIronwailAppImage(path string) ironwailBuild {
	abs, err := filepath.Abs(path)
	if err != nil {
		return ironwailBuild{}
	}
	dir, err := os.MkdirTemp("", "fps-bridge-ironwail-")
	if err != nil {
		return ironwailBuild{}
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, abs, "--appimage-extract", "usr/bin/*")
	cmd.Dir = dir
	cmd.WaitDelay = time.Second
	if cmd.Run() != nil {
		return ironwailBuild{}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "squashfs-root", "usr", "bin", "*"))
	for _, f := range files {
		if info, err := os.Lstat(f); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if b := readIronwail(f); b.known {
			return b
		}
	}
	return ironwailBuild{}
}
