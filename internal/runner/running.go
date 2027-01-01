package runner

import (
	"os"
	"path/filepath"
	"strings"
)

// Running are the names, in lower case, of the processes that were alive.
type Running []string

// Processes reads them.
func Processes() Running {
	entries, _ := filepath.Glob("/proc/[0-9]*/comm")
	var out Running
	for _, e := range entries {
		b, err := os.ReadFile(e)
		comm := strings.ToLower(strings.TrimSpace(string(b)))
		if err == nil && !strings.HasSuffix(comm, ".test") { // not the tests of our own packages
			out = append(out, comm)
		}
	}
	return out
}

// Any reports whether one of them contains one of names (lower case).
func (r Running) Any(names ...string) bool {
	for _, comm := range r {
		for _, n := range names {
			if n != "" && strings.Contains(comm, n) {
				return true
			}
		}
	}
	return false
}
