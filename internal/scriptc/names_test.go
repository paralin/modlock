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
