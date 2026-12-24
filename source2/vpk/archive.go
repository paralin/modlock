package vpk

import (
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/pkg/errors"
)

// Archive is an archive on disk, read one file at a time: a single-file
// archive such as an addon's, or a directory such as the game's
// pak01_dir.vpk whose files live in numbered parts beside it.
type Archive struct {
	// path is the archive's directory file.
	path string
	// dataStart is where the directory file's own embedded data starts.
	dataStart int64
	// entries are the files' records by name.
	entries map[string]entry
}

// OpenArchive reads the directory of the archive at path.
func OpenArchive(path string) (*Archive, error) {
	// Open the directory file only while reading its records.
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	// Index the records by name.
	archive := &Archive{path: path, entries: make(map[string]entry)}
	archive.dataStart, err = walk(f, func(file entry) { archive.entries[file.name] = file })
	if err != nil {
		return nil, errors.Wrap(err, path)
	}
	return archive, nil
}

// Names returns the archive's file names in order.
func (a *Archive) Names() []string {
	return slices.Sorted(maps.Keys(a.entries))
}

// Size returns the length of the file name, and whether the archive holds it.
func (a *Archive) Size(name string) (int64, bool) {
	file, ok := a.entries[name]
	return file.size(), ok
}

// ReadFile reads the file name: its preload bytes, then the rest from the
// directory file or the numbered part that holds it.
func (a *Archive) ReadFile(name string) ([]byte, error) {
	// Find the file and the part holding its data.
	file, ok := a.entries[strings.ToLower(name)]
	if !ok {
		return nil, errors.Errorf("%s holds no %s", a.path, name)
	}
	if file.length == 0 {
		return file.preload, nil
	}
	part, offset := a.path, a.dataStart+int64(file.offset)
	if file.archive != embedded {
		number := strconv.Itoa(int(file.archive))
		number = strings.Repeat("0", max(0, 3-len(number))) + number
		part, offset = strings.TrimSuffix(a.path, "_dir.vpk")+"_"+number+".vpk", int64(file.offset)
	}

	// Read the data after the preload bytes.
	f, err := os.Open(part)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data := make([]byte, file.size())
	rest := data[copy(data, file.preload):]
	if _, err := io.ReadFull(io.NewSectionReader(f, offset, int64(len(rest))), rest); err != nil {
		return nil, errors.Wrapf(err, "read %s from %s", name, part)
	}
	return data, nil
}
