package studio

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

// TestEntityTransform checks that an entity's yaw turns x toward y, that its
// pitch turns x down, and that its scales apply along its own axes.
func TestEntityTransform(t *testing.T) {
	for _, test := range []struct {
		name   string
		values map[string]any
		want   []float32
	}{
		{"unturned", map[string]any{"origin": "1 2 3"}, []float32{1, 0, 0, 1, 0, 1, 0, 2, 0, 0, 1, 3}},
		{"yaw", map[string]any{"angles": "0 90 0", "scales": "2 1 1"}, []float32{0, -1, 0, 0, 2, 0, 0, 0, 0, 0, 1, 0}},
		{"pitch", map[string]any{"angles": []any{90.0, 0.0, 0.0}}, []float32{0, 0, 1, 0, 0, 1, 0, 0, -1, 0, 0, 0}},
	} {
		if got := entity(test.values).transform(1); !near(got, test.want) {
			t.Errorf("%s: got %v, want %v", test.name, got, test.want)
		}
	}
}

// TestRuntimeLight checks which lights draw at runtime, and that the physical
// classes read brightness in stops and fall off with the square of distance.
func TestRuntimeLight(t *testing.T) {
	// A baked light and a disabled one draw nothing.
	lamp := func(mode float64, more map[string]any) map[string]any {
		values := map[string]any{"directlight": mode, "brightness": 2.0, "color": "255 255 255"}
		for key, value := range more {
			values[key] = value
		}
		return values
	}
	if runtimeLight("light_omni2", lamp(1, nil)) != nil {
		t.Error("a baked light drew at runtime")
	}
	if runtimeLight("light_omni2", lamp(directDynamic, map[string]any{"enabled": false})) != nil {
		t.Error("a disabled light drew at runtime")
	}

	// Brightness is stops for the physical class and a factor for the older.
	physical := runtimeLight("light_omni2", lamp(directStationary, map[string]any{"bakedshadowindex": 0.0}))
	if !near(physical.Color, []float32{4, 4, 4}) || !near(physical.Attenuation, []float32{0, 0, 1e-4}) || physical.Shadow != 1 {
		t.Errorf("physical light read as %v", physical)
	}
	older := runtimeLight("light_omni", lamp(directDynamic, nil))
	if !near(older.Color, []float32{2, 2, 2}) || !near(older.Attenuation, []float32{math.Pi, 0, 0}) || older.Shadow != 0 {
		t.Errorf("older light read as %v", older)
	}
}

// TestExposure checks that the exposure is the point nearest none
// between a volume's limits, given as stops or as factors.
func TestExposure(t *testing.T) {
	for _, test := range []struct {
		name   string
		values map[string]any
		want   float32
	}{
		{"around none", map[string]any{"minlogexposure": -1.0, "maxlogexposure": 1.0}, 0},
		{"above none", map[string]any{"minlogexposure": 0.5, "maxlogexposure": 1.0}, 0.5},
		{"factors", map[string]any{"minexposure": 0.25, "maxexposure": 0.5}, -1},
		{"compensated", map[string]any{"exposurecompensation": 2.0}, 2},
	} {
		if got := exposure(test.values); got != test.want {
			t.Errorf("%s: got %v, want %v", test.name, got, test.want)
		}
	}
}

// TestFogVolume checks that a fog volume replaces the haze's color and light
// only when it says so, and that one without a box is left out.
func TestFogVolume(t *testing.T) {
	// The compiler keeps the unused color and light of a volume.
	values := map[string]any{
		"origin":              []any{100.0, 0.0, 0.0},
		"box_mins":            []any{-10.0, -10.0, -10.0},
		"box_maxs":            []any{10.0, 10.0, 10.0},
		"Shape":               2.0,
		"FogStrength":         0.5,
		"TintColor":           []any{255.0, 0.0, 0.0},
		"FogIndirectStrength": 3.0,
	}
	plain := fogVolume(values)
	if plain == nil || plain.Shape != FogVolume_HEIGHT || plain.Strength != 0.5 || plain.Falloff != 1 || len(plain.Color) != 0 || plain.Relit {
		t.Errorf("plain volume read as %v", plain)
	}

	// Its overrides take them.
	values["OverrideTintColor"], values["OverrideFogIndirectStrength"] = true, true
	if tinted := fogVolume(values); !near(tinted.Color, []float32{1, 0, 0}) || !tinted.Relit || tinted.Indirect != 3 {
		t.Errorf("tinted volume read as %v", tinted)
	}
	delete(values, "box_maxs")
	if fogVolume(values) != nil {
		t.Error("a volume without a box holds haze")
	}
}
