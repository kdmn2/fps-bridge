//go:build linux

package playlog

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// openPTY makes a pseudo-terminal: what is written to tty can be read from master. Programs flush
// each line on a terminal; into a file or pipe the last lines, the ones that explain a crash,
// would be lost with the program's buffer.
func openPTY() (master, tty *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	fd := int(master.Fd())
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err == nil {
		err = unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0)
	}
	if err == nil {
		tty, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	}
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	// Fd put the file into blocking mode; the reader needs Close to end its Read.
	if err := unix.SetNonblock(fd, true); err != nil {
		master.Close()
		tty.Close()
		return nil, nil, err
	}
	m := os.NewFile(uintptr(mustDup(fd)), "ptmx")
	master.Close()
	return m, tty, nil
}

func mustDup(fd int) int {
	n, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return -1
	}
	return n
}
