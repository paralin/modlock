package scriptc

import (
	"bytes"
	"sort"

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
	// Collect remapped function names from subsection 1.
	type entry struct {
		index uint32
		name  string
	}
	var entries []entry
	walkFunctionNames(r, func(oldIdx uint32, name string) {
		if m.hasPanic && oldIdx == m.panic {
			return
		}
		entries = append(entries, entry{index: m.function(oldIdx), name: name})
	})
	if len(entries) == 0 {
		return nil, false, nil
	}

	// Sort by remapped index and encode a valid "name" custom section.
	sort.Slice(entries, func(i, j int) bool { return entries[i].index < entries[j].index })
	var subBuf []byte
	subBuf = appendU32(subBuf, uint32(len(entries)))
	for _, e := range entries {
		subBuf = appendU32(subBuf, e.index)
		subBuf = appendName(subBuf, e.name)
	}
	out := appendName(nil, "name")
	out = append(out, nameSubFunction)
	out = appendU32(out, uint32(len(subBuf)))
	out = append(out, subBuf...)
	return out, true, nil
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
		id := r.byte()
		size := int(r.u32())
		payload := r.bytes(size)
		if r.err != nil {
			break
		}
		if id == sectionCustom {
			cr := &reader{data: payload}
			if cr.name() == "name" && cr.err == nil {
				walkFunctionNames(cr, func(idx uint32, name string) {
					names[idx] = name
				})
				continue
			}
		}
		out = append(out, id)
		out = appendU32(out, uint32(len(payload)))
		out = append(out, payload...)
	}
	if r.err != nil {
		return nil, nil, r.err
	}
	return names, out, nil
}

// walkFunctionNames decodes every complete (index, name) entry from
// subsection 1 (function names) of a "name" custom section. Non-function
// subsections are skipped; a truncated subsection or entry stops the walk.
func walkFunctionNames(r *reader, yield func(index uint32, name string)) {
	for !r.done() && r.err == nil {
		subID := r.byte()
		subLen := int(r.u32())
		data := r.bytes(subLen)
		if r.err != nil {
			return
		}
		if subID != nameSubFunction {
			continue
		}
		sub := &reader{data: data}
		count := sub.u32()
		if sub.err != nil {
			return
		}
		for range count {
			idx := sub.u32()
			name := sub.name()
			if sub.err != nil {
				return
			}
			yield(idx, name)
		}
	}
}
