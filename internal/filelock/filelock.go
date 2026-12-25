// Package filelock locks files between processes. The operating system
// releases a lock when its holder exits, however it exits.
package filelock

import (
	"os"

	"github.com/pkg/errors"
)

// ErrLocked reports that another process holds a lock against the request.
var ErrLocked = errors.New("locked by another process")

// Lock opens path and locks it, exclusively or shared with other shared
// holders. With wait false it returns ErrLocked at once when the lock is
// held against it. Closing the file releases the lock, and so does the
// process exiting.
func Lock(path string, exclusive, wait bool) (*os.File, error) {
	// Open the lock file, creating it once.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := LockOpen(f, exclusive, wait); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
