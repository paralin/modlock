package vpk

import (
	"io/fs"
	"path"
	"testing/fstest"

	"github.com/pkg/errors"
)

// maxFolders bounds how many folders an archive shown as a directory may
// hold, since a folder takes far more memory than the two bytes that name one
// in a deep path.
const maxFolders = 1 << 18

// folders is a read-only tree of in-memory files, indexed by folder: each
// folder's path maps to its own files and folders by their full paths. Opening
// a folder reads that folder alone, where one fstest.MapFS of the whole tree
// reads every file in it.
type folders map[string]fstest.MapFS

// newFolders indexes files by folder. A file that shares its path with a
// folder hides the folder.
func newFolders(files map[string][]byte) (folders, error) {
	index := folders{".": {}}
	for name, body := range files {
		// Add the file to its folder, then each folder that is new to the one
		// above it, up to one the tree already holds.
		entry := &fstest.MapFile{Data: body, Mode: 0o644}
		for known := false; !known; {
			above := path.Dir(name)
			_, known = index[above]
			if !known {
				if len(index) == maxFolders {
					return nil, errors.Errorf("the archive holds more than %d folders", maxFolders)
				}
				index[above] = fstest.MapFS{}
			}
			if entry.Mode.IsRegular() || index[above][name] == nil {
				index[above][name] = entry
			}
			name, entry = above, &fstest.MapFile{Mode: fs.ModeDir | 0o555}
		}
	}
	return index, nil
}

// Open opens name from its folder, or lists it when it is a folder itself.
func (f folders) Open(name string) (fs.File, error) {
	// A file opens from the folder that holds it.
	above := f[path.Dir(name)]
	if entry := above[name]; entry != nil && entry.Mode.IsRegular() {
		return above.Open(name)
	}

	// A folder lists its own entries.
	folder, ok := f[name]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return folder.Open(name)
}

// _ is a type assertion
var _ fs.FS = folders(nil)
