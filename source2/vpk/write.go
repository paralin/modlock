package vpk

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"hash/crc32"
	"io"
	"io/fs"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/pkg/errors"
)

// member is one file Write packs: its place in the directory and its bytes'
// size and checksum.
type member struct {
	// file is the file's path in the tree.
	file string
	// extension is the file's extension without its dot, or " " for none.
	extension string
	// directory is the file's directory, or " " for the root.
	directory string
	// name is the file's name without its extension.
	name string
	// size is the file's length in bytes.
	size int64
	// crc is the CRC-32 of the file's bytes.
	crc uint32
}

// Write packs every regular file in tree into one version 1 Valve archive on
// w, the layout the resource compiler writes: no preload bytes, and each
// file's data stored after the directory, in directory order. Files are
// ordered by extension, directory and name, so equal trees pack to equal
// bytes. Paths keep their case; the game reads lowercase resource names.
// Write reads each file twice, once for its checksum and once to copy it, and
// fails if a file changes in between.
func Write(w io.Writer, tree fs.FS) error {
	// List every regular file, then checksum each one.
	members, err := list(tree)
	if err != nil {
		return err
	}
	for i := range members {
		sum := crc32.NewIEEE()
		if err := members[i].copy(sum, tree); err != nil {
			return err
		}
		members[i].crc = sum.Sum32()
	}

	// Write the header and the directory, then each file's data in
	// directory order.
	head, err := encodeDirectory(members)
	if err != nil {
		return err
	}
	if _, err := w.Write(head); err != nil {
		return err
	}
	for _, file := range members {
		if err := file.copy(w, tree); err != nil {
			return err
		}
	}
	return nil
}

// Size returns the length of the archive Write packs from tree, reading only
// the files' sizes.
func Size(tree fs.FS) (int64, error) {
	// The archive is its header, its directory and every file's bytes.
	members, err := list(tree)
	if err != nil {
		return 0, err
	}
	head, err := encodeDirectory(members)
	size := int64(len(head))
	for _, file := range members {
		size += file.size
	}
	return size, err
}

// list returns every regular file in tree as a member without its checksum,
// sorted by extension, directory and name.
func list(tree fs.FS) ([]member, error) {
	// Split each file's path into the groups the directory names it by.
	var members []member
	err := fs.WalkDir(tree, ".", func(file string, entry fs.DirEntry, err error) error {
		// Skip directories and anything else that holds no bytes.
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		stored, err := entry.Info()
		if err != nil {
			return err
		}

		// Refuse a name the directory cannot hold: an empty name ends a group.
		directory, name := path.Split(file)
		dotted := path.Ext(name)
		name = strings.TrimSuffix(name, dotted)
		if name == "" {
			return errors.Errorf("%s has no name before its extension", file)
		}
		members = append(members, member{
			file:      file,
			extension: cmp.Or(strings.TrimPrefix(dotted, "."), " "),
			directory: cmp.Or(strings.TrimSuffix(directory, "/"), " "),
			name:      name,
			size:      stored.Size(),
		})
		return nil
	})

	// Order the files as the directory groups them.
	slices.SortFunc(members, func(a, b member) int {
		return cmp.Or(cmp.Compare(a.extension, b.extension), cmp.Compare(a.directory, b.directory), cmp.Compare(a.name, b.name))
	})
	return members, err
}

// copy copies the member's bytes from tree to w, failing if its size changed
// since list read it.
func (m member) copy(w io.Writer, tree fs.FS) error {
	// Copy at most one byte more than the listed size.
	f, err := tree.Open(m.file)
	if err != nil {
		return err
	}
	defer f.Close()
	copied, err := io.Copy(w, io.LimitReader(f, m.size+1))
	if err != nil {
		return errors.Wrap(err, m.file)
	}

	// Refuse a file that grew or shrank.
	if copied != m.size {
		return errors.Errorf("%s changed while packing", m.file)
	}
	return nil
}

// encodeDirectory encodes the header and directory of an archive of sorted
// members: each extension, then each directory in it, then each name with its
// record, every list ended by an empty string. Data offsets follow directory
// order.
func encodeDirectory(members []member) ([]byte, error) {
	// Encode each member after the group it opens.
	var tree bytes.Buffer
	var offset int64
	for i, file := range members {
		// Open a new extension or directory group when the file starts one.
		switch {
		case i == 0:
			tree.WriteString(file.extension + "\x00" + file.directory + "\x00")
		case file.extension != members[i-1].extension:
			tree.WriteString("\x00\x00" + file.extension + "\x00" + file.directory + "\x00")
		case file.directory != members[i-1].directory:
			tree.WriteString("\x00" + file.directory + "\x00")
		}

		// Write the name and its record, pointing at the next data offset.
		if offset+file.size > math.MaxUint32 {
			return nil, errors.New("archive data exceeds 4 GiB")
		}
		var record [18]byte
		binary.LittleEndian.PutUint32(record[0:], file.crc)
		binary.LittleEndian.PutUint16(record[6:], embedded)
		binary.LittleEndian.PutUint32(record[8:], uint32(offset))
		binary.LittleEndian.PutUint32(record[12:], uint32(file.size))
		binary.LittleEndian.PutUint16(record[16:], terminator)
		tree.WriteString(file.name + "\x00")
		tree.Write(record[:])
		offset += file.size
	}

	// End the last name and directory lists, then the extensions.
	if len(members) != 0 {
		tree.WriteString("\x00\x00")
	}
	tree.WriteByte(0)

	// Put the header before the directory.
	head := binary.LittleEndian.AppendUint32(nil, signature)
	head = binary.LittleEndian.AppendUint32(head, 1)
	head = binary.LittleEndian.AppendUint32(head, uint32(tree.Len()))
	return append(head, tree.Bytes()...), nil
}
