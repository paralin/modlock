//go:build !windows

package filelock

import (
	"os"

	"github.com/pkg/errors"
	"golang.org/x/sys/unix"
)

// LockOpen locks the open file f as Lock does, for a caller that opened the
// file itself. It leaves f open when the lock fails.
func LockOpen(f *os.File, exclusive, wait bool) error {
	// Take the lock in its mode, waiting for it only when asked.
	how := unix.LOCK_SH
	if exclusive {
		how = unix.LOCK_EX
	}
	if !wait {
		how |= unix.LOCK_NB
	}
	var err error
	for {
		err = unix.Flock(int(f.Fd()), how)
		if err != unix.EINTR {
			break
		}
	}
	if errors.Is(err, unix.EWOULDBLOCK) {
		return ErrLocked
	}
	return err
}
