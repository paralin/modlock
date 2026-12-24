package scriptc

import (
	"bytes"

	"github.com/pkg/errors"
)

// header opens every WebAssembly binary: the magic bytes and version 1.
var header = []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}

// The section ids the fit rewrites.
const (
	// sectionCustom holds named data, such as debug names.
	sectionCustom = 0
	// sectionType lists the function types.
	sectionType = 1
	// sectionImport lists the imports.
	sectionImport = 2
	// sectionFunction lists each defined function's type.
	sectionFunction = 3
	// sectionGlobal lists the defined globals.
	sectionGlobal = 6
	// sectionExport lists the exports.
	sectionExport = 7
	// sectionStart names the start function.
	sectionStart = 8
	// sectionElement lists the table element segments.
	sectionElement = 9
	// sectionCode holds the function bodies.
	sectionCode = 10
)

// section is one section of a module.
type section struct {
	// id identifies the section's kind.
	id byte
	// payload holds the section's contents.
	payload []byte
}

// readSections splits a WebAssembly module into its sections.
func readSections(wasm []byte) ([]section, error) {
	// Check the header, then take each section whole.
	if !bytes.HasPrefix(wasm, header) {
		return nil, errors.New("the module is not WebAssembly version 1")
	}
	r := &reader{data: wasm, pos: len(header)}
	var sections []section
	for !r.done() {
		id := r.byte()
		sections = append(sections, section{id: id, payload: r.bytes(int(r.u32()))})
	}
	if r.err != nil {
		return nil, errors.Wrap(r.err, "read the module")
	}
	return sections, nil
}

// names returns a reader of the name section's subsections, or false for any
// other section.
func (s section) names() (*reader, bool) {
	r := &reader{data: s.payload}
	return r, s.id == sectionCustom && r.name() == "name"
}

// appendSection appends a section with its id and size.
func appendSection(out []byte, id byte, payload []byte) []byte {
	out = appendU32(append(out, id), uint32(len(payload)))
	return append(out, payload...)
}
