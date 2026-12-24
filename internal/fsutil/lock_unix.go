//go:build !windows

package fsutil

import (
	"os"

	"github.com/pkg/errors"
	"golang.org/x/sys/unix"
)

// LockOpen locks the open file f, exclusively or shared with other shared
// holders. With wait false it returns ErrLocked at once when the lock is held
// against it. The operating system releases the lock when f closes or the
// process exits, however it exits. LockOpen leaves f open when it fails.
func LockOpen(f *os.File, exclusive, wait bool) error {
	// Choose the lock's mode, waiting for it only when asked.
	how := unix.LOCK_SH
	if exclusive {
		how = unix.LOCK_EX
	}
	if !wait {
		how |= unix.LOCK_NB
	}

	// Ask again when a signal interrupts the wait.
	err := unix.Flock(int(f.Fd()), how)
	for errors.Is(err, unix.EINTR) {
		err = unix.Flock(int(f.Fd()), how)
	}
	if errors.Is(err, unix.EWOULDBLOCK) {
		return ErrLocked
	}
	return err
}
