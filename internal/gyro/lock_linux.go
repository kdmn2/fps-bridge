package gyro

import (
	"os"

	"golang.org/x/sys/unix"
)

// lock is held shared by every game that runs, and alone by whoever changes the controls. The
// kernel lets go of it when the process ends, however that happens.
type lock struct{ f *os.File }

func openLock(path string) *lock {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return &lock{}
	}
	return &lock{f}
}

// alone takes the lock for itself, false when a game holds it.
func (l *lock) alone() bool { return l.take(unix.LOCK_EX) }
func (l *lock) share()      { l.take(unix.LOCK_SH) }

func (l *lock) take(how int) bool {
	return l != nil && l.f != nil && unix.Flock(int(l.f.Fd()), how|unix.LOCK_NB) == nil
}

func (l *lock) close() {
	if l != nil && l.f != nil {
		l.f.Close()
	}
}
