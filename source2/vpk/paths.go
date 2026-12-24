// Package vpk reads and writes Valve archives (VPK), the packages Source 2
// games mount their resources from.
package vpk

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
	"path"
	"strings"

	"github.com/pkg/errors"
)

// signature opens every Valve archive directory.
const signature = 0x55aa1234

// embedded is the archive index of a file stored in the directory archive
// itself, after the directory tree.
const embedded = 0x7fff

// terminator ends every file's directory record.
const terminator = 0xffff

// maxDirectory bounds the directory, so a reader never loads a payload of
// many gigabytes in its place.
const maxDirectory = 64 << 20

// entry is one file's directory record.
type entry struct {
	// name is the file's cleaned, lowercase path.
	name string
	// preload are the bytes stored in the directory record.
	preload []byte
	// archive is the index of the archive holding the rest of the file.
	archive uint16
	// offset is where the rest starts in that archive.
	offset uint32
	// length is how many bytes the rest spans.
	length uint32
}

// size returns the file's whole length.
func (e entry) size() int64 { return int64(len(e.preload)) + int64(e.length) }

// Paths reads only a Valve archive's directory, including split-archive
// indexes, and returns the names of its files. It skips their payloads.
func Paths(source io.Reader) (map[string]struct{}, error) {
	files := make(map[string]struct{})
	if _, err := walk(source, func(file entry) { files[file.name] = struct{}{} }); err != nil {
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
	var claimed int64
	dataStart, err := walk(bytes.NewReader(archive), func(file entry) {
		entries = append(entries, file)
		claimed += file.size()
	})
	if err != nil {
		return nil, err
	}

	// An archive stores each file's bytes once, so its records claim no more
	// bytes than it holds. Records that share data would make the joins below
	// copy it once each.
	if claimed > int64(len(archive)) {
		return nil, errors.New("VPK records claim more bytes than the archive holds")
	}

	// Join each file's preload bytes and its embedded data.
	files := make(map[string][]byte, len(entries))
	for _, file := range entries {
		data := file.preload
		if file.length != 0 {
			start := dataStart + int64(file.offset)
			end := start + int64(file.length)
			switch {
			case file.archive != embedded:
				return nil, errors.Errorf("%s is stored in a separate archive part", file.name)
			case end > int64(len(archive)):
				return nil, errors.Errorf("%s runs past the end of the archive", file.name)
			case len(data) == 0:
				data = archive[start:end]
			default:
				data = append(data, archive[start:end]...)
			}
		}
		files[file.name] = data
	}
	return files, nil
}

// walk reads a Valve archive's directory, passing each file's record to
// visit, and returns where the directory archive's embedded data starts.
func walk(source io.Reader, visit func(entry)) (int64, error) {
	// Read the header; version 2 adds four section sizes.
	var header [12]byte
	if _, err := io.ReadFull(source, header[:]); err != nil {
		return 0, err
	}
	if binary.LittleEndian.Uint32(header[:]) != signature {
		return 0, errors.New("invalid VPK signature")
	}
	treeStart := int64(len(header))
	switch binary.LittleEndian.Uint32(header[4:]) {
	case 1:
	case 2:
		if _, err := io.CopyN(io.Discard, source, 16); err != nil {
			return 0, err
		}
		treeStart += 16
	default:
		return 0, errors.New("unsupported VPK version")
	}

	// Read no more than the directory.
	size := int64(binary.LittleEndian.Uint32(header[8:]))
	if size == 0 || size > maxDirectory {
		return 0, errors.New("VPK directory exceeds the supported 64 MiB limit")
	}
	tree := bufio.NewReader(io.LimitReader(source, size))

	// The records are grouped by extension, directory and file name.
	err := group(tree, func(extension string) error {
		return group(tree, func(directory string) error {
			return group(tree, func(name string) error {
				file, err := readEntry(tree, extension, directory, name)
				if err == nil {
					visit(file)
				}
				return err
			})
		})
	})
	return treeStart + size, err
}

// group passes each string of a directory list to visit, which reads what
// belongs to it, up to the empty string that ends the list.
func group(tree *bufio.Reader, visit func(string) error) error {
	for {
		value, err := tree.ReadString(0)
		if err != nil || value == "\x00" {
			return err
		}
		if err := visit(value[:len(value)-1]); err != nil {
			return err
		}
	}
}

// readEntry reads the record of the file name in directory, where " " stands
// for no extension and for the root directory.
func readEntry(tree *bufio.Reader, extension, directory, name string) (entry, error) {
	// Read the record, whose leading checksum is not verified, and its
	// preload bytes.
	var record [18]byte
	if _, err := io.ReadFull(tree, record[:]); err != nil {
		return entry{}, err
	}
	if binary.LittleEndian.Uint16(record[16:]) != terminator {
		return entry{}, errors.New("invalid VPK directory record")
	}
	preload := make([]byte, binary.LittleEndian.Uint16(record[4:]))
	if _, err := io.ReadFull(tree, preload); err != nil {
		return entry{}, err
	}

	// Name the file by its cleaned path inside the content directory.
	if extension != " " {
		name += "." + extension
	}
	if directory != " " {
		name = directory + "/" + name
	}
	name = path.Clean(strings.ToLower(strings.ReplaceAll(name, `\`, "/")))
	if name == ".." || strings.HasPrefix(name, "../") || path.IsAbs(name) {
		return entry{}, errors.New("VPK resource name escapes its content directory")
	}
	return entry{
		name:    name,
		preload: preload,
		archive: binary.LittleEndian.Uint16(record[6:]),
		offset:  binary.LittleEndian.Uint32(record[8:]),
		length:  binary.LittleEndian.Uint32(record[12:]),
	}, nil
}
