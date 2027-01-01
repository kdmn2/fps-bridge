// Package couchdoom takes out of couch-doom what bridges up to v0.29 put there: their launchers in
// its menu and their descriptions of maps. The bridge has nothing else to do with couch-doom.
package couchdoom

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"fps-bridge/internal/fsutil"
)

var exeName = regexp.MustCompile(`^(couchdoom|couch-doom)$`)

var searchRoots = []string{"Apps", "Applications", "Games", "Documents", "Downloads", ".local/bin", "Desktop"}

// StateDir finds the folder a couch-doom keeps its settings in: "state" beside a program below home
// (a few folders deep) or in the PATH directories, else the one in the user's data folder. "" when
// there is none.
func StateDir(home string, pathDirs []string) string {
	exe := ""
	consider := func(p string) {
		if exe != "" || !exeName.MatchString(strings.ToLower(filepath.Base(p))) {
			return
		}
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			exe = p
		}
	}
	for _, r := range searchRoots {
		fsutil.Walk(filepath.Join(home, r), 3, consider)
	}
	for _, d := range pathDirs {
		if d != "" && exe == "" {
			fsutil.Walk(d, 1, consider)
		}
	}
	if exe != "" {
		return filepath.Join(filepath.Dir(exe), "state")
	}
	if p := filepath.Join(home, ".local/share/couch-doom/state"); fsutil.Exists(p) {
		return p
	}
	return ""
}
