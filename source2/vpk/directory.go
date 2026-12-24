package vpk

import (
	"bufio"
	"encoding/binary"
	"io"
	"path"
	"strings"

	"github.com/pkg/errors"
)

const (
	// signature opens every Valve archive directory.
	signature = 0x55aa1234
	// headerSize is the length of a version 1 header.
	headerSize = 12
	// sectionSizes is the length of what version 2 adds to the header, the
	// sizes of the sections after the directory.
	sectionSizes = 16
	// recordSize is the length of a file's record, which follows its name.
	recordSize = 18
	// recordEnd closes every record.
	recordEnd = 0xffff
	// embedded is the archive index of a file stored in the directory archive
	// itself, after the directory tree.
	embedded = 0x7fff
)

const (
	// maxDirectory bounds the directory, so that reading one never reads
	// multi-gigabyte game or mod payloads.
	maxDirectory = 64 << 20
	// maxName bounds a file's path, well past the 260 characters Windows
	// opens. Every file repeats its directory's path, so longer names would
	// grow far past the directory that stores each path once.
	maxName = 1024
	// maxNames bounds the paths of all of an archive's files together.
	maxNames = 256 << 20
)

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

// walk reads a Valve archive's directory, passing each file's record to
// visit, and returns where the directory archive's embedded data starts.
func walk(source io.Reader, visit func(entry)) (int64, error) {
	// Read no further than the directory.
	treeAt, size, err := readHeader(source)
	if err != nil {
		return 0, err
	}
	tree := &treeReader{source: bufio.NewReader(io.LimitReader(source, size))}

	// Its records are grouped by extension, then directory, then name.
	err = tree.each(func(extension string) error {
		return tree.each(func(directory string) error {
			return tree.each(func(name string) error {
				file, err := tree.file(extension, directory, name)
				if err != nil {
					return err
				}
				visit(file)
				return nil
			})
		})
	})
	if err != nil {
		return 0, err
	}
	return treeAt + size, nil
}

// readHeader reads a Valve archive's header and returns its length and the
// length of the directory after it.
func readHeader(source io.Reader) (int64, int64, error) {
	// Read the fields both versions share.
	var header [headerSize]byte
	if _, err := io.ReadFull(source, header[:]); err != nil {
		return 0, 0, err
	}
	if binary.LittleEndian.Uint32(header[:4]) != signature {
		return 0, 0, errors.New("invalid VPK signature")
	}

	// Skip the section sizes version 2 adds.
	length := int64(headerSize)
	switch binary.LittleEndian.Uint32(header[4:8]) {
	case 1:
	case 2:
		if _, err := io.CopyN(io.Discard, source, sectionSizes); err != nil {
			return 0, 0, err
		}
		length += sectionSizes
	default:
		return 0, 0, errors.New("unsupported VPK version")
	}

	// Refuse a directory too large to be a game's.
	size := int64(binary.LittleEndian.Uint32(header[8:]))
	if size == 0 || size > maxDirectory {
		return 0, 0, errors.New("VPK directory exceeds the supported 64 MiB limit")
	}
	return length, size, nil
}

// treeReader reads an archive's directory tree.
type treeReader struct {
	// source is the rest of the tree.
	source *bufio.Reader
	// names is the length of every path read so far.
	names int
}

// each reads strings up to the empty one that ends their list, passing each to
// visit, which reads what follows it.
func (t *treeReader) each(visit func(string) error) error {
	for {
		value, err := t.source.ReadString(0)
		if err != nil {
			return err
		}
		if value == "\x00" {
			return nil
		}
		if err := visit(strings.TrimSuffix(value, "\x00")); err != nil {
			return err
		}
	}
}

// file reads the record and the preload bytes of the file name, which the tree
// lists under extension and directory.
func (t *treeReader) file(extension, directory, name string) (entry, error) {
	// Read the record and its preload bytes.
	var record [recordSize]byte
	if _, err := io.ReadFull(t.source, record[:]); err != nil {
		return entry{}, err
	}
	if binary.LittleEndian.Uint16(record[16:]) != recordEnd {
		return entry{}, errors.New("invalid VPK directory record")
	}
	preload := make([]byte, binary.LittleEndian.Uint16(record[4:6]))
	if _, err := io.ReadFull(t.source, preload); err != nil {
		return entry{}, err
	}

	// Refuse a path too long to be a game's before joining it.
	length := len(directory) + 1 + len(name) + 1 + len(extension)
	if t.names += length; length > maxName || t.names > maxNames {
		return entry{}, errors.New("the VPK directory's file names are too long")
	}
	file, err := joinName(extension, directory, name)
	if err != nil {
		return entry{}, err
	}
	return entry{
		name:    file,
		preload: preload,
		archive: binary.LittleEndian.Uint16(record[6:8]),
		offset:  binary.LittleEndian.Uint32(record[8:12]),
		length:  binary.LittleEndian.Uint32(record[12:16]),
	}, nil
}

// joinName returns the cleaned, lowercase path of the file name inside the
// content directory. The tree writes " " for no extension and for the root.
func joinName(extension, directory, name string) (string, error) {
	// Join the parts the tree keeps apart.
	if extension != " " {
		name += "." + extension
	}
	if directory != " " {
		name = directory + "/" + name
	}

	// Refuse a path that leaves the content directory.
	name = path.Clean(strings.ToLower(strings.ReplaceAll(name, `\`, "/")))
	if name == "." || name == ".." || strings.HasPrefix(name, "../") || path.IsAbs(name) {
		return "", errors.New("VPK resource name escapes its content directory")
	}
	return name, nil
}
