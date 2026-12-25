//go:build !unix

package fsutil

import "syscall"

// Replace puts another program in this process's place, where the system can do that.
func Replace(path string, args, env []string) error { return syscall.Exec(path, args, env) }
