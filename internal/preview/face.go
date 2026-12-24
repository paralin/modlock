package preview

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"unicode/utf16"
)

// faceFile reports whether name is a face file Panorama loads.
func faceFile(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".otf" || ext == ".ttf"
}

// face is one face file with the family, weight and style its tables give.
type face struct {
	file   string
	family string
	weight uint16
	italic bool
}

// readFaceFile reads the family, weight and style of the face file name in
// dir, reading only its table directory and the tables that name them.
func readFaceFile(dir fs.FS, name string) (face, error) {
	// Open the file for reading out of order, or read it whole when the
	// filesystem offers no such access.
	file, err := dir.Open(name)
	if err != nil {
		return face{}, err
	}
	defer file.Close()
	at, ok := file.(io.ReaderAt)
	if !ok {
		data, err := io.ReadAll(file)
		if err != nil {
			return face{}, err
		}
		at = bytes.NewReader(data)
	}

	// Read the face and note its file.
	each, err := readFace(at)
	each.file = name
	return each, err
}

// readFace reads an OpenType face's family from its name table, preferring
// the typographic family that groups its weights, and its weight and italic
// style from its OS/2 table.
func readFace(r io.ReaderAt) (face, error) {
	// Find the name and OS/2 tables in the table directory.
	var header [12]byte
	if _, err := r.ReadAt(header[:], 0); err != nil {
		return face{}, err
	}
	tables := make([]byte, 16*int(binary.BigEndian.Uint16(header[4:])))
	if _, err := r.ReadAt(tables, 12); err != nil {
		return face{}, err
	}
	table := func(tag string) ([]byte, error) {
		for record := tables; len(record) >= 16; record = record[16:] {
			if string(record[:4]) != tag {
				continue
			}
			offset := binary.BigEndian.Uint32(record[8:])
			length := binary.BigEndian.Uint32(record[12:])
			if length > 1<<20 {
				return nil, fmt.Errorf("%s table of %d bytes", tag, length)
			}
			data := make([]byte, length)
			_, err := r.ReadAt(data, int64(offset))
			return data, err
		}
		return nil, fmt.Errorf("no %s table", tag)
	}

	// The family is the typographic family, else the legacy one.
	names, err := table("name")
	if err != nil {
		return face{}, err
	}
	each := face{family: cmp.Or(faceName(names, 16), faceName(names, 1)), weight: 400}
	if each.family == "" {
		return face{}, fmt.Errorf("no family name")
	}

	// The weight and italic bit come from OS/2.
	if os2, err := table("OS/2"); err == nil && len(os2) >= 64 {
		if weight := binary.BigEndian.Uint16(os2[4:]); weight >= 1 && weight <= 1000 {
			each.weight = weight
		}
		each.italic = binary.BigEndian.Uint16(os2[62:])&1 != 0
	}
	return each, nil
}

// faceName returns the Windows Unicode name with id in a name table, in US
// English when the table has it, or empty.
func faceName(names []byte, id uint16) string {
	// Read the table's record count and where its strings start.
	if len(names) < 6 {
		return ""
	}
	count := int(binary.BigEndian.Uint16(names[2:]))
	strs := int(binary.BigEndian.Uint16(names[4:]))

	// Keep the last matching name until a US English one ends the search.
	var found string
	for i := range count {
		record := names[6+12*i:]
		if len(record) < 12 {
			break
		}
		platform := binary.BigEndian.Uint16(record[0:])
		encoding := binary.BigEndian.Uint16(record[2:])
		language := binary.BigEndian.Uint16(record[4:])
		if platform != 3 || encoding != 1 || binary.BigEndian.Uint16(record[6:]) != id {
			continue
		}
		start := strs + int(binary.BigEndian.Uint16(record[10:]))
		end := start + int(binary.BigEndian.Uint16(record[8:]))
		if end > len(names) {
			continue
		}
		units := make([]uint16, (end-start)/2)
		for j := range units {
			units[j] = binary.BigEndian.Uint16(names[start+2*j:])
		}
		found = strings.TrimSpace(string(utf16.Decode(units)))
		if language == 0x409 {
			return found
		}
	}
	return found
}
