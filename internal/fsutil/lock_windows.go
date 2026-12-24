//go:build windows

package fsutil

import (
	"os"

	"github.com/pkg/errors"
	"golang.org/x/sys/windows"
)

// LockOpen locks the open file f, exclusively or shared with other shared
// holders. With wait false it returns ErrLocked at once when the lock is held
// against it. The operating system releases the lock when f closes or the
// process exits, however it exits. LockOpen leaves f open when it fails.
func LockOpen(f *os.File, exclusive, wait bool) error {
	// Choose the lock's mode, waiting for it only when asked.
	var flags uint32
	if exclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	if !wait {
		flags |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}

	// Lock the file's first byte, which stands for the whole file.
	err := windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &windows.Overlapped{})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return ErrLocked
	}
	return err
}
