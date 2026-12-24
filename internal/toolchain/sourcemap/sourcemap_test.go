package sourcemap

import "testing"

// TestLocateWithNames finds the source place and symbol of two generated
// columns.
func TestLocateWithNames(t *testing.T) {
	// Line 1 col 1 -> src/game.ts:1:1 name "bytesEqual"; col 5 -> src/game.ts:1:3 name "convertStyle".
	raw := []byte(`{"version":3,"sources":["src/game.ts"],"names":["bytesEqual","convertStyle"],"mappings":"AAAAA,IAAEC"}`)
	m, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	pos, ok := m.Locate(1, 1)
	if !ok || pos.Source != "src/game.ts" || pos.Line != 1 || pos.Column != 1 || pos.Name != "bytesEqual" {
		t.Fatalf("got %+v, ok=%v; want bytesEqual at src/game.ts:1:1", pos, ok)
	}
	pos, ok = m.Locate(1, 5)
	if !ok || pos.Source != "src/game.ts" || pos.Line != 1 || pos.Column != 3 || pos.Name != "convertStyle" {
		t.Fatalf("got %+v, ok=%v; want convertStyle at src/game.ts:1:3", pos, ok)
	}
}
