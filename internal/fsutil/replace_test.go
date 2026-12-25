//go:build linux

package fsutil

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

func TestReplaceHandsNothingOn(t *testing.T) {
	if os.Getenv("REPLACE_HELPER") != "" {
		var p [2]int
		if err := syscall.Pipe(p[:]); err != nil { // like the AppImage's: open across an exec
			t.Fatal(err)
		}
		t.Fatal(Replace("/bin/sh", []string{"sh", "-c", "echo replaced; for n in 3 4 5 6 7 8 9; do readlink /proc/$$/fd/$n; done; exit 0"}, os.Environ()))
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestReplaceHandsNothingOn$")
	cmd.Env = append(os.Environ(), "REPLACE_HELPER=1")
	out, err := cmd.Output()
	if err != nil || !strings.HasPrefix(string(out), "replaced") || strings.Contains(string(out), "pipe:") {
		t.Fatalf("%v\n%s", err, out)
	}
}
