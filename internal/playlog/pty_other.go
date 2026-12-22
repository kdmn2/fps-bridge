//go:build !linux

package playlog

import (
	"errors"
	"os"
)

func openPTY() (master, tty *os.File, err error) {
	return nil, nil, errors.New("no pseudo-terminals here")
}
