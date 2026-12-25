// Package vpk reads and writes Valve archives (VPK), the packages Source 2
// games mount their resources from.
package vpk

import (
	"bytes"
	"io"

	"github.com/pkg/errors"
)

// Paths reads only a Valve archive's directory, including split-archive
// indexes. Payloads are skipped; compatibility checks need resource names
// only.
func Paths(source io.Reader) (map[string]struct{}, error) {
	files := make(map[string]struct{})
	_, err := walk(source, func(file entry) {
		files[file.name] = struct{}{}
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// Files reads every file of a single-file Valve archive. A file without
// preload bytes aliases archive. An archive split across numbered parts is
// refused.
func Files(archive []byte) (map[string][]byte, error) {
	// Read the directory and the offset of the embedded data after it.
	var entries []entry
	dataStart, err := walk(bytes.NewReader(archive), func(file entry) {
		entries = append(entries, file)
	})
	if err != nil {
		return nil, err
	}

	// An archive stores each file's bytes once, so its records claim no more
	// bytes than it holds. Records that share data would make the joins below
	// copy it once each.
	var claimed int64
	for _, file := range entries {
		claimed += int64(len(file.preload)) + int64(file.length)
	}
	if claimed > int64(len(archive)) {
		return nil, errors.New("VPK records claim more bytes than the archive holds")
	}

	// Join each file's preload bytes and its embedded data.
	files := make(map[string][]byte, len(entries))
	for _, file := range entries {
		if file.length == 0 {
			files[file.name] = file.preload
			continue
		}
		if file.archive != embedded {
			return nil, errors.Errorf("%s is stored in a separate archive part", file.name)
		}
		start := dataStart + int64(file.offset)
		end := start + int64(file.length)
		if end > int64(len(archive)) {
			return nil, errors.Errorf("%s runs past the end of the archive", file.name)
		}
		if len(file.preload) == 0 {
			files[file.name] = archive[start:end]
			continue
		}
		files[file.name] = append(file.preload, archive[start:end]...)
	}
	return files, nil
}
