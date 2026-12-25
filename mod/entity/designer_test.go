package entity

import (
	"testing"

	"github.com/paralin/modlock/mod"
)

// baseKeys are key values a class shares with its base.
type baseKeys struct {
	// Name is a text key.
	Name *string `key:"targetname"`
	// Hidden is a key left unset.
	Hidden *bool `key:"hidden"`
}

// testKeys are key values of each type a key takes.
type testKeys struct {
	baseKeys
	// Enabled is a boolean key.
	Enabled *bool `key:"enabled"`
	// Lane is an integer key.
	Lane *int32 `key:"lane"`
	// Scale is a number key.
	Scale *float32 `key:"scale"`
	// Tint is a color key.
	Tint *uint32 `key:"tint"`
	// Origin is a position key.
	Origin *mod.Vector `key:"origin"`
	// Facing is a rotation key.
	Facing *mod.Angles `key:"angles"`
}

// TestKeyValues encodes each key the struct sets, its base's included, and
// none for a nil struct.
func TestKeyValues(t *testing.T) {
	// Encode one key of each type.
	values := keyValues(&testKeys{
		baseKeys: baseKeys{Name: new("boss")},
		Enabled:  new(false),
		Lane:     new(int32(2)),
		Scale:    new(float32(1.5)),
		Tint:     new(uint32(0xff0000ff)),
		Origin:   &mod.Vector{Z: 128},
		Facing:   &mod.Angles{Pitch: 1, Yaw: 2, Roll: 3},
	})

	// The base's come first, and a false or unset key differ.
	want := []string{"targetname", "enabled", "lane", "scale", "tint", "origin", "angles"}
	if len(values) != len(want) {
		t.Fatalf("encoded %d keys, want %d: %v", len(values), len(want), values)
	}
	for i, key := range want {
		if values[i].GetKey() != key {
			t.Errorf("key %d is %q, want %q", i, values[i].GetKey(), key)
		}
	}
	if values[0].GetValue().GetText() != "boss" || values[1].GetValue().GetBoolean() || values[2].GetValue().GetInteger() != 2 ||
		values[3].GetValue().GetNumber() != 1.5 || values[4].GetValue().GetColor() != 0xff0000ff || values[5].GetValue().GetVector().GetZ() != 128 {
		t.Errorf("encoded %v", values)
	}
	if facing := values[6].GetValue().GetVector(); facing.GetX() != 1 || facing.GetY() != 2 || facing.GetZ() != 3 {
		t.Errorf("encoded the rotation as %v", facing)
	}
	if values := keyValues((*testKeys)(nil)); values != nil {
		t.Errorf("encoded %v for no keys", values)
	}
}
