package scriptc

import "testing"

func TestExtractNamesStripsNameSection(t *testing.T) {
	// Build a minimal wasm module with a "name" custom section holding two functions.
	var sub []byte
	sub = appendU32(sub, 2)
	sub = appendU32(sub, 0)
	sub = appendName(sub, "host_call")
	sub = appendU32(sub, 42)
	sub = appendName(sub, "Game_frame")

	payload := appendName(nil, "name")
	payload = append(payload, nameSubFunction)
	payload = appendU32(payload, uint32(len(sub)))
	payload = append(payload, sub...)

	mod := append([]byte(nil), wasmMagic...)
	mod = append(mod, sectionCustom)
	mod = appendU32(mod, uint32(len(payload)))
	mod = append(mod, payload...)

	names, stripped, err := ExtractNames(mod)
	if err != nil {
		t.Fatal(err)
	}
	if names[0] != "host_call" || names[42] != "Game_frame" || len(names) != 2 {
		t.Fatalf("unexpected names: %v", names)
	}
	if len(stripped) != len(wasmMagic) {
		t.Fatalf("stripped len = %d, want %d", len(stripped), len(wasmMagic))
	}
}

// TestWalkFunctionNamesSubsectionsAndTruncation verifies that non-function
// subsections before and after subsection 1 are skipped and that malformed or
// truncated subsections stop cleanly without yielding partial entries.
func TestWalkFunctionNamesSubsectionsAndTruncation(t *testing.T) {
	// Encode subsection 0 (module name), subsection 1 (functions), and subsection 2 (locals).
	modSub := appendName(nil, "demo")
	var fnSub []byte
	fnSub = appendU32(fnSub, 2)
	fnSub = appendU32(fnSub, 1)
	fnSub = appendName(fnSub, "alpha")
	fnSub = appendU32(fnSub, 3)
	fnSub = appendName(fnSub, "beta")
	localSub := []byte{0x00}

	// Assemble subsections 0, 1, and 2 in sequence.
	var section []byte
	for _, sub := range []struct {
		id   byte
		body []byte
	}{{0, modSub}, {nameSubFunction, fnSub}, {2, localSub}} {
		section = append(section, sub.id)
		section = appendU32(section, uint32(len(sub.body)))
		section = append(section, sub.body...)
	}

	got := map[uint32]string{}
	walkFunctionNames(&reader{data: section}, func(idx uint32, name string) {
		got[idx] = name
	})
	if len(got) != 2 || got[1] != "alpha" || got[3] != "beta" {
		t.Fatalf("subsection walk got %v, want {1:alpha 3:beta}", got)
	}

	// Truncate inside the second entry of subsection 1 followed by another subsection 1.
	var truncSub []byte
	truncSub = appendU32(truncSub, 2)
	truncSub = appendU32(truncSub, 7)
	truncSub = appendName(truncSub, "ok")
	truncSub = appendU32(truncSub, 8)
	truncSub = appendU32(truncSub, 10)
	truncSub = append(truncSub, "short"...)

	var malformed []byte
	malformed = append(malformed, nameSubFunction)
	malformed = appendU32(malformed, uint32(len(truncSub)))
	malformed = append(malformed, truncSub...)
	malformed = append(malformed, nameSubFunction)
	malformed = appendU32(malformed, uint32(len(fnSub)))
	malformed = append(malformed, fnSub...)

	got = map[uint32]string{}
	walkFunctionNames(&reader{data: malformed}, func(idx uint32, name string) {
		got[idx] = name
	})
	if len(got) != 1 || got[7] != "ok" {
		t.Fatalf("truncated subsection walk got %v, want only {7:ok}", got)
	}

	// Truncated subsection length stops immediately without yielding anything.
	var shortHeader []byte
	shortHeader = append(shortHeader, nameSubFunction)
	shortHeader = appendU32(shortHeader, 99)
	shortHeader = append(shortHeader, 0x01, 0x00)
	got = map[uint32]string{}
	walkFunctionNames(&reader{data: shortHeader}, func(idx uint32, name string) {
		got[idx] = name
	})
	if len(got) != 0 {
		t.Fatalf("truncated header walk got %v, want empty", got)
	}
}
