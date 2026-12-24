package entitylump

import (
	"io/fs"
	"slices"
	"testing"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
)

// TestWalk visits a lump's entities, then its children's, and goes on past a
// child that is missing while reporting it.
func TestWalk(t *testing.T) {
	// Store a parent whose first child is missing.
	files := map[string][]byte{
		"a.vents_c": lump(t, []any{"missing.vents", "b.vents"}, "one", "two"),
		"b.vents_c": lump(t, nil, "three"),
	}
	read := func(name string) ([]byte, error) {
		if data, ok := files[name]; ok {
			return data, nil
		}
		return nil, fs.ErrNotExist
	}

	// Walk from the name the world lists.
	names := Lumps(map[string]any{"m_entityLumps": []any{"a.vents", "", "b.vents_c"}})
	if !slices.Equal(names, []string{"a.vents_c", "b.vents_c"}) {
		t.Fatalf("lumps %v", names)
	}
	var got []string
	err := Walk(read, names[0], func(values map[string]any) { got = append(got, values["name"].(string)) })
	if err != fs.ErrNotExist || !slices.Equal(got, []string{"one", "two", "three"}) {
		t.Fatalf("visited %v: %v", got, err)
	}
}

// lump compiles an entity lump of named entities and child lumps.
func lump(t *testing.T, children []any, names ...string) []byte {
	// Encode the lump's data.
	t.Helper()
	var entities []any
	for _, name := range names {
		entities = append(entities, map[string]any{"keyValues3Data": map[string]any{"values": map[string]any{"name": name}}})
	}
	data, err := kv3.Encode(map[string]any{"m_entityKeyValues": entities, "m_childLumps": children})
	if err != nil {
		t.Fatal(err)
	}

	// Store it as the resource's DATA block.
	compiled, err := resource.Write(1, []resource.Block{{Tag: "DATA", Data: data}})
	if err != nil {
		t.Fatal(err)
	}
	return compiled
}

// TestNumber reads the ways a lump stores a number.
func TestNumber(t *testing.T) {
	for value, want := range map[any]float64{" 2.5 ": 2.5, "x": 0, true: 1, false: 0, int64(-3): -3, nil: 0} {
		if got := Number(value); got != want {
			t.Errorf("Number(%#v) = %v, want %v", value, got, want)
		}
	}
}
