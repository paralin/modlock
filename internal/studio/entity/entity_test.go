package entity

import (
	"math"
	"testing"
)

// near reports whether two rows of numbers agree within a hair.
func near(got, want []float32) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if math.Abs(float64(got[i]-want[i])) > 1e-4 {
			return false
		}
	}
	return true
}

// TestTransform checks that an entity's yaw turns x toward y, that its
// pitch turns x down, and that its scales apply along its own axes.
func TestTransform(t *testing.T) {
	for _, test := range []struct {
		name   string
		values Values
		want   []float32
	}{
		{"unturned", Values{"origin": "1 2 3"}, []float32{1, 0, 0, 1, 0, 1, 0, 2, 0, 0, 1, 3}},
		{"yaw", Values{"angles": "0 90 0", "scales": "2 1 1"}, []float32{0, -1, 0, 0, 2, 0, 0, 0, 0, 0, 1, 0}},
		{"pitch", Values{"angles": []any{90.0, 0.0, 0.0}}, []float32{0, 0, 1, 0, 0, 1, 0, 0, -1, 0, 0, 0}},
	} {
		if got := test.values.Transform(1); !near(got, test.want) {
			t.Errorf("%s: got %v, want %v", test.name, got, test.want)
		}
	}
}
