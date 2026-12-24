package scriptc

import (
	"bytes"
	"maps"
	"slices"

	"github.com/pkg/errors"
)

// nameSubFunction is the WebAssembly "name" custom section subsection id for
// function names.
const nameSubFunction = 1

// wasmMagic is the 8-byte WebAssembly binary preamble and version 1 header.
var wasmMagic = []byte{0x00, 'a', 's', 'm', 1, 0, 0, 0}

// rewriteNameSection remaps the function-name subsection of a "name" custom
// section through m.function, dropping removed imports and other subsections
// whose indices would be stale.
func (m *module) rewriteNameSection(r *reader) ([]byte, bool, error) {
	// Remap each function's name, dropping the panic import's.
	names := map[uint32]string{}
	for index, name := range functionNames(r) {
		if !m.hasPanic || index != m.panic {
			names[m.function(index)] = name
		}
	}
	if len(names) == 0 {
		return nil, false, nil
	}

	// Encode the subsection in index order.
	functions := appendU32(nil, uint32(len(names)))
	for _, index := range slices.Sorted(maps.Keys(names)) {
		functions = appendU32(functions, index)
		functions = appendName(functions, names[index])
	}

	// Wrap it in a "name" custom section.
	section := append(appendName(nil, "name"), nameSubFunction)
	section = appendU32(section, uint32(len(functions)))
	return append(section, functions...), true, nil
}

// ExtractNames reads the function-name map from wasm's "name" custom section
// and returns both the map and a copy of wasm with every "name" custom section
// stripped so shipped modules stay small.
func ExtractNames(wasm []byte) (map[uint32]string, []byte, error) {
	// Verify the WebAssembly header.
	if len(wasm) < len(wasmMagic) || !bytes.Equal(wasm[:len(wasmMagic)], wasmMagic) {
		return nil, nil, errors.New("not a WebAssembly module")
	}

	// Walk sections, extracting function names and copying everything else.
	r := &reader{data: wasm[len(wasmMagic):]}
	out := append([]byte(nil), wasmMagic...)
	names := map[uint32]string{}
	for !r.done() && r.err == nil {
		// Read the section.
		id := r.byte()
		payload := r.bytes(int(r.u32()))
		if r.err != nil {
			break
		}

		// Keep a name section's names, and every other section whole.
		if id == sectionCustom {
			custom := &reader{data: payload}
			if custom.name() == "name" && custom.err == nil {
				maps.Copy(names, functionNames(custom))
				continue
			}
		}
		out = appendU32(append(out, id), uint32(len(payload)))
		out = append(out, payload...)
	}
	if r.err != nil {
		return nil, nil, r.err
	}
	return names, out, nil
}

// functionNames decodes every complete entry of subsection 1, the function
// names by index, of a "name" custom section. Other subsections are skipped;
// a truncated subsection or entry stops the read.
func functionNames(r *reader) map[uint32]string {
	names := map[uint32]string{}
	for !r.done() && r.err == nil {
		// Find the subsection.
		kind := r.byte()
		sub := &reader{data: r.bytes(int(r.u32()))}
		if r.err != nil {
			break
		}
		if kind != nameSubFunction {
			continue
		}

		// Read its entries.
		for range sub.u32() {
			index, name := sub.u32(), sub.name()
			if sub.err != nil {
				break
			}
			names[index] = name
		}
		if sub.err != nil {
			break
		}
	}
	return names
}
