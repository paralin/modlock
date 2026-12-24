// Package fsutil locks files between processes, replaces files whole, and
// retries file operations that Windows refuses while another process holds the
// file for a moment.
package fsutil

import (
	"os"

	"github.com/pkg/errors"
)

// ErrLocked reports that another process holds a lock against the request.
var ErrLocked = errors.New("locked by another process")

// Lock opens path, creating it if missing, and locks it as LockOpen does.
// Closing the returned file releases the lock.
func Lock(path string, exclusive, wait bool) (*os.File, error) {
	// Open the lock file, creating it once, and close it if the lock is refused.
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
