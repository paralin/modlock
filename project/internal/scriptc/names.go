package scriptc

import (
	"bytes"
	"cmp"
	"slices"
)

// nameSubFunction is the id of the name section's subsection that names the
// functions.
const nameSubFunction = 1

// nameSection returns a name section that names each function r names by its
// index after the fit, or false when r names none. It leaves out the panic
// import, which the fit removes, and the other subsections, whose indices the
// fit would leave stale.
func (m *module) nameSection(r *reader) ([]byte, bool) {
	// Map each named function to its new index.
	type entry struct {
		index uint32
		name  string
	}
	var entries []entry
	walkFunctionNames(r, func(index uint32, name string) {
		if !m.hasPanic || index != m.panic {
			entries = append(entries, entry{index: m.function(index), name: name})
		}
	})
	if len(entries) == 0 {
		return nil, false
	}

	// Name them in index order, as the format requires.
	slices.SortFunc(entries, func(a, b entry) int { return cmp.Compare(a.index, b.index) })
	names := appendU32(nil, uint32(len(entries)))
	for _, e := range entries {
		names = appendName(appendU32(names, e.index), e.name)
	}

	// Hold the names in the section's only subsection.
	out := append(appendName(nil, "name"), nameSubFunction)
	return append(appendU32(out, uint32(len(names))), names...), true
}

// ExtractNames returns the name of each function wasm names, by its index, and
// a copy of wasm without its name sections, so a shipped module stays small.
func ExtractNames(wasm []byte) (map[uint32]string, []byte, error) {
	// Split the module into its sections.
	sections, err := readSections(wasm)
	if err != nil {
		return nil, nil, err
	}

	// Read each name section and copy the others.
	names := map[uint32]string{}
	out := bytes.Clone(header)
	for _, s := range sections {
		if r, ok := s.names(); ok {
			walkFunctionNames(r, func(index uint32, name string) { names[index] = name })
			continue
		}
		out = appendSection(out, s.id, s.payload)
	}
	return names, out, nil
}

// walkFunctionNames calls visit with the index and name of each function the
// name section's subsections in r name, skipping the other subsections. A
// truncated subsection or entry ends the walk.
func walkFunctionNames(r *reader, visit func(index uint32, name string)) {
	for !r.done() {
		// Take one subsection.
		id := r.byte()
		names := &reader{data: r.bytes(int(r.u32()))}
		if r.err != nil {
			return
		}
		if id != nameSubFunction {
			continue
		}

		// Visit its entries.
		count := names.u32()
		for range count {
			index, name := names.u32(), names.name()
			if names.err != nil {
				return
			}
			visit(index, name)
		}
		if names.err != nil {
			return
		}
	}
}
