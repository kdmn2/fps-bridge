package gui

import (
	"path/filepath"
	"syscall"
)

// onOwnDrive reports whether another drive is mounted at dir.
func onOwnDrive(dir string) bool {
	var a, b syscall.Stat_t
	return syscall.Stat(dir, &a) == nil && syscall.Stat(filepath.Dir(dir), &b) == nil && a.Dev != b.Dev
}
