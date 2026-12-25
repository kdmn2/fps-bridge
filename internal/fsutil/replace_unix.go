//go:build unix

package fsutil

import (
	"os"
	"strconv"
	"syscall"
)

// Replace puts another program in this process's place; it only returns on failure. Nothing but
// the standard streams is handed on. Without that the AppImage's helper process, which keeps its
// files mounted for as long as anyone holds a pipe to it, would stay behind at every update and
// every game, looking like another copy of the bridge.
func Replace(path string, args, env []string) error {
	for _, dir := range []string{"/proc/self/fd", "/dev/fd"} {
		es, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range es {
			if fd, err := strconv.Atoi(e.Name()); err == nil && fd > 2 {
				syscall.CloseOnExec(fd)
			}
		}
		break
	}
	return syscall.Exec(path, args, env)
}
