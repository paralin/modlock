package studio

import (
	"math"
	"strings"

	"github.com/paralin/modlock/source2/entitylump"
	"github.com/paralin/modlock/source2/kv3"
)

// directDynamic and directStationary are the directlight values of a light the
// game draws at runtime: one with shadows of its own, and one through baked
// shadows. Any other light is baked into the lightmaps and probes, or gives no
// direct light.
const (
	directDynamic    = 2
	directStationary = 3
)

// lightUnit is the distance in units at which a light's brightness is its own.
const lightUnit = 100.0

// lighting names a world's lightmaps, or returns nil for a world built without
// them.
func lighting(data map[string]any) *Lighting {
	// Name the lightmaps by their role.
	info, _ := data["m_worldLightingInfo"].(map[string]any)
	if info == nil || info["m_bHasLightmaps"] != true {
		return nil
	}
	out := &Lighting{UvScale: vector(info["m_vLightmapUvScale"])}
	for _, item := range kv3.List(info["m_lightMaps"]) {
		name, _ := item.(string)
		switch {
		case strings.HasSuffix(name, "/directional_irradiance_sh2_dc.vtex"):
			out.Irradiance = name + "_c"
		case strings.HasSuffix(name, "/directional_irradiance_sh2_lum.vtex"):
			out.Direction = name + "_c"
		case strings.HasSuffix(name, "/direct_light_shadows.vtex"):
			out.Shadows = name + "_c"
		}
	}
	if out.Irradiance == "" {
		return nil
	}

	return out
}

// runtimeLight returns the light an entity's values describe, or nil for a
// light the game does not draw at runtime.
func runtimeLight(class string, values map[string]any) *Light {
	// Keep the lights drawn at runtime; the rest are baked, or off.
	mode := entitylump.Number(values["directlight"])
	if values["enabled"] == false || values["enabled"] == "0" || mode != directDynamic && mode != directStationary {
		return nil
	}

	// Pick the light's kind by its class. The physical classes give brightness
	// in stops and dim with the square of the distance. The older ones give it
	// as a factor and name how they dim.
	light := &Light{Kind: Light_KIND_POINT, Inner: 180, Outer: 180, Attenuation: []float32{0, 0, 1 / (lightUnit * lightUnit)}}
	brightness := entitylump.Number(values["brightness"])
	switch class {
	case "light_environment":
		light.Kind = Light_KIND_SUN
	case "light_omni":
		light.Attenuation = attenuation(values)
	case "light_spot":
		light.Attenuation = attenuation(values)
		light.Inner = float32(entitylump.Number(values["innerconeangle"]))
		light.Outer = float32(entitylump.Number(values["outerconeangle"]))
	case "light_omni2":
		brightness = math.Exp2(brightness)
		light.Inner = float32(entityNumberOr(values["inner_angle"], 180))
		light.Outer = float32(entityNumberOr(values["outer_angle"], 180))
	case "light_barn", "light_rect":
		brightness = math.Exp2(brightness)
		light.Kind = Light_KIND_AREA
	}
	brightness *= entityNumberOr(values["brightnessscale"], 1)
	if brightness <= 0 {
		return nil
	}
	light.Color = linearColor(values["color"], brightness)

	// Place it and aim it along its forward axis.
	light.Origin = vector(values["origin"])
	light.Direction = forward(vector(values["angles"]))
	light.Range = float32(entitylump.Number(values["range"]))
	light.Bounds = lightBounds(values)

	// Only a stationary light has a channel of baked shadows.
	if index := entityNumberOr(values["bakedshadowindex"], -1); mode == directStationary && index >= 0 {
		light.Shadow = uint32(index) + 1
	}
	return light
}

// attenuation returns how an older light dims: by the factors it names, and
// not at all short of its range when it names none. Its brightness is what
// reaches a surface, which gives back one part in pi of it.
func attenuation(values map[string]any) []float32 {
	near, square := entitylump.Number(values["attenuation1"]), entitylump.Number(values["attenuation2"])
	if near <= 0 && square <= 0 {
		return []float32{math.Pi, 0, 0}
	}
	return []float32{0, float32(math.Pi * near / lightUnit), float32(math.Pi * square / (lightUnit * lightUnit))}
}

// lightBounds returns the 3x4 row-major transform from the world into the unit
// box an area light stays inside, or nil for a light without one.
func lightBounds(values map[string]any) []float32 {
	// Read the box: its center, its half sizes and its angles.
	if entitylump.Number(values["precomputedfieldsvalid"]) == 0 {
		return nil
	}
	center, extent := vector(values["precomputedobborigin"]), vector(values["precomputedobbextent"])
	if len(center) != 3 || len(extent) != 3 || min(extent[0], extent[1], extent[2]) <= 0 {
		return nil
	}

	// Its axes in the world are the columns of its turn, so each row of the
	// inverse is one axis over that axis's half size.
	turn := entityTransform(map[string]any{"angles": values["precomputedobbangles"]}, 1)
	var out []float32
	for axis := range 3 {
		x, y, z := turn[axis]/extent[axis], turn[4+axis]/extent[axis], turn[8+axis]/extent[axis]
		out = append(out, x, y, z, -(x*center[0] + y*center[1] + z*center[2]))
	}
	return out
}

// forward returns the unit forward axis of Source pitch, yaw and roll angles
// in degrees.
func forward(angles []float32) []float32 {
	if len(angles) < 2 {
		return []float32{1, 0, 0}
	}
	pitch := float64(angles[0]) * math.Pi / 180
	yaw := float64(angles[1]) * math.Pi / 180
	return []float32{
		float32(math.Cos(pitch) * math.Cos(yaw)),
		float32(math.Cos(pitch) * math.Sin(yaw)),
		float32(-math.Sin(pitch)),
	}
}

// linear converts an sRGB component to linear light.
func linear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

// vector returns the numbers of an entity value as floats: a decoded list, or
// text of numbers with spaces between.
func vector(value any) []float32 {
	if text, ok := value.(string); ok {
		fields := strings.Fields(text)
		out := make([]float32, len(fields))
		for i, field := range fields {
			out[i] = float32(entitylump.Number(field))
		}
		return out
	}
	items := kv3.List(value)
	out := make([]float32, len(items))
	for i, item := range items {
		out[i] = float32(entitylump.Number(item))
	}
	return out
}

// entityNumberOr returns an entity value as a number, or fallback when it
// is missing.
func entityNumberOr(value any, fallback float64) float64 {
	if value == nil {
		return fallback
	}
	return entitylump.Number(value)
}
