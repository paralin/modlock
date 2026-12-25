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

	mod := append([]byte(nil), header...)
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
	if len(stripped) != len(header) {
		t.Fatalf("stripped len = %d, want %d", len(stripped), len(header))
	}
}

// TestWalkFunctionNamesSkipsOtherSubsections checks that subsections before
// and after the functions' own are skipped.
func TestWalkFunctionNamesSkipsOtherSubsections(t *testing.T) {
	// Lay the module's name, the functions and an empty list of locals in a row.
	section := appendSubsection(nil, 0, appendName(nil, "demo"))
	section = appendSubsection(section, nameSubFunction, twoFunctions())
	section = appendSubsection(section, 2, []byte{0x00})

	// Expect only the functions.
	if got := walkedNames(section); len(got) != 2 || got[1] != "alpha" || got[3] != "beta" {
		t.Fatalf("subsection walk got %v, want {1:alpha 3:beta}", got)
	}
}

// TestWalkFunctionNamesStopsAtTruncation checks that a subsection cut short
// ends the walk without a partial name, even with a whole one after it.
func TestWalkFunctionNamesStopsAtTruncation(t *testing.T) {
	// Cut a subsection inside its second name.
	cut := appendU32(nil, 2)
	cut = appendName(appendU32(cut, 7), "ok")
	cut = append(appendU32(appendU32(cut, 8), 10), "short"...)
	section := appendSubsection(nil, nameSubFunction, cut)
	section = appendSubsection(section, nameSubFunction, twoFunctions())
	if got := walkedNames(section); len(got) != 1 || got[7] != "ok" {
		t.Fatalf("truncated subsection walk got %v, want only {7:ok}", got)
	}

	// Claim more bytes than the section holds.
	section = append(appendU32([]byte{nameSubFunction}, 99), 0x01, 0x00)
	if got := walkedNames(section); len(got) != 0 {
		t.Fatalf("truncated header walk got %v, want empty", got)
	}
}

// twoFunctions returns a function name subsection's body, with alpha at 1 and
// beta at 3.
func twoFunctions() []byte {
	body := appendU32(nil, 2)
	body = appendName(appendU32(body, 1), "alpha")
	return appendName(appendU32(body, 3), "beta")
}

// appendSubsection appends a name subsection to section.
func appendSubsection(section []byte, id byte, body []byte) []byte {
	return append(appendU32(append(section, id), uint32(len(body))), body...)
}

// walkedNames returns the names walkFunctionNames yields, by function index.
func walkedNames(section []byte) map[uint32]string {
	names := map[uint32]string{}
	walkFunctionNames(&reader{data: section}, func(index uint32, name string) { names[index] = name })
	return names
}
