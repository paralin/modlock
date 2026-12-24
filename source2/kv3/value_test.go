package kv3

import "testing"

func TestValueHelpers(t *testing.T) {
	// Verify List returns slices and rejects non-slice values.
	items := []any{int64(1), "a"}
	if got := List(items); len(got) != 2 {
		t.Fatalf("List(items) len = %d, want 2", len(got))
	}
	if got := List("not-a-list"); got != nil {
		t.Fatalf("List(string) = %v, want nil", got)
	}

	// Verify Number converts decoded KV3 numeric types and rejects strings/bools.
	for _, tc := range []struct {
		in   any
		want float64
	}{
		{int64(-4), -4},
		{uint64(9), 9},
		{float64(2.5), 2.5},
		{"42", 0},
		{true, 0},
		{nil, 0},
	} {
		if got := Number(tc.in); got != tc.want {
			t.Errorf("Number(%#v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
