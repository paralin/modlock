package lightbake

import (
	"math"
	"testing"
)

// TestRigPower checks that a light's power is how bright white looks at the
// distance it is measured at, whatever its kind.
func TestRigPower(t *testing.T) {
	down := vec3{0, 0, -1}
	for _, r := range []RigLight{
		{Kind: "sphere", Color: vec3{1, 1, 1}, Power: 2},
		{Kind: "panel", Toward: down, Size: vec2{10, 20}, Color: vec3{1, 1, 1}, Power: 2},
	} {
		l, err := r.light()
		if err != nil {
			t.Fatal(err)
		}
		if bright := l.Color[0] / (100 * 100) / math.Pi; math.Abs(float64(bright-2)) > 1e-4 {
			t.Errorf("%s: a white surface 100 units away looks %v, want 2", r.Kind, bright)
		}
	}
}

// TestRigPanel checks a panel lies square to its aim with its width level.
func TestRigPanel(t *testing.T) {
	r := RigLight{Kind: "panel", Toward: vec3{1, 0, -1}, Size: vec2{40, 10}}
	l, err := r.light()
	if err != nil {
		t.Fatal(err)
	}
	if l.AxisU[2] != 0 || math.Abs(float64(length(l.AxisU)-20)) > 1e-3 || math.Abs(float64(length(l.AxisV)-5)) > 1e-3 {
		t.Errorf("axes are %v and %v", l.AxisU, l.AxisV)
	}
	for _, axis := range []vec3{l.AxisU, l.AxisV} {
		if d := axis[0]*l.Direction[0] + axis[1]*l.Direction[1] + axis[2]*l.Direction[2]; math.Abs(float64(d)) > 1e-4 {
			t.Errorf("axis %v is not square to %v", axis, l.Direction)
		}
	}
}

// TestRigAim checks that a light that needs an aim refuses to go without.
func TestRigAim(t *testing.T) {
	for _, r := range []RigLight{{Kind: "panel"}, {Kind: "sun"}, {Kind: "sphere", Cone: vec2{10, 20}}, {Kind: "lamp", Toward: vec3{1, 0, 0}}} {
		if _, err := r.light(); err == nil {
			t.Errorf("%+v was accepted", r)
		}
	}
}
