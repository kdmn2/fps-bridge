//go:build !linux

package gyro

// InputPlumber is Linux only: nothing is ever switched here.
type lock struct{}

func openLock(string) *lock { return &lock{} }
func (l *lock) alone() bool { return false }
func (l *lock) share()      {}
func (l *lock) close()      {}
