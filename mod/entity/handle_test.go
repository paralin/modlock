package entity

import "testing"

// TestNamedKeepsNobodyApart checks that a handle field without a value
// addresses the handle no entity has, and not entity 0.
func TestNamedKeepsNobodyApart(t *testing.T) {
	for _, c := range []struct {
		value any
		want  uint32
	}{{nil, noEntity}, {float64(0), 0}, {float64(42), 42}} {
		if got := named[CBaseEntity](c.value).Handle; got != c.want {
			t.Errorf("a field holding %v addresses %d, want %d", c.value, got, c.want)
		}
	}
}
