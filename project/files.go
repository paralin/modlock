package project

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/paralin/modlock/internal/fsutil"
	"github.com/pkg/errors"
)

// writeFile writes data to path, making its directory.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// replaceFile writes data to path through a staged copy beside it, so a
// failed write leaves the previous file in place.
func replaceFile(path string, data []byte) error {
	if err := os.WriteFile(path+".tmp", data, 0o644); err != nil {
		return err
	}
	return fsutil.Rename(path+".tmp", path)
}

// replaceDir puts the directory staged in place of final, or only removes
// final when nothing was staged.
func replaceDir(staged, final string) error {
	// Remove the previous directory.
	if err := os.RemoveAll(final); err != nil {
		return err
	}
	if _, err := os.Stat(staged); errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	// Move the staged one there.
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return err
	}
	return fsutil.Rename(staged, final)
}

// writeOrRemove writes data to path, or removes path when data is nil. label
// names the file in an error.
func writeOrRemove(path string, data []byte, label string) error {
	if data != nil {
		return errors.Wrap(os.WriteFile(path, data, 0o644), "write the "+label)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.Wrap(err, "remove the previous "+label)
	}
	return nil
}

// installTree copies every file of library into dir, leaving files that
// already match alone.
func installTree(dir string, library fs.FS) error {
	err := fs.WalkDir(library, ".", func(name string, entry fs.DirEntry, err error) error {
		// Read the library's file.
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := fs.ReadFile(library, name)
		if err != nil {
			return err
		}

		// Write it unless the project has it.
		target := filepath.Join(dir, filepath.FromSlash(name))
		if existing, err := os.ReadFile(target); err == nil && bytes.Equal(existing, content) {
			return nil
		}
		return writeFile(target, content)
	})
	return errors.Wrap(err, "install the modlock library")
}
