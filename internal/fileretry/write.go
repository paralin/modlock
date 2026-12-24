package fileretry

import (
	"math/rand/v2"
	"os"
	"strconv"
)

// WriteFile replaces the file at path with data in one step, or creates it
// with permissions perm. It writes a temporary file beside path, syncs it to
// disk and renames it over path, so a reader, a full disk or a crash never
// leaves part of data at path. Each call has a temporary file of its own, so
// several processes may write one path, and the last one stays. The rename
// retries while another process holds path, as Do does, so a call can take
// five seconds.
func WriteFile(path string, data []byte, perm os.FileMode) error {
	// Write the whole file beside path.
	staged := path + "." + strconv.FormatUint(rand.Uint64(), 36) + ".tmp"
	file, err := os.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer os.Remove(staged)
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if closed := file.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return err
	}

	// Put it in place.
	return Rename(staged, path)
}
