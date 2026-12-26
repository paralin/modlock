package studio

import (
	"math"
	"strings"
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
func lighting(data fields) *Lighting {
	// Name the lightmaps by their role.
	info := data.object("m_worldLightingInfo")
	if !info.is("m_bHasLightmaps") {
		return nil
	}
	out := &Lighting{UvScale: entity(info).vector("m_vLightmapUvScale")}
	for _, item := range info.list("m_lightMaps") {
		name := asString(item)
		switch {
		case strings.HasSuffix(name, "/directional_irradiance_sh2_dc.vtex"):
			out.Irradiance = name + "_c"
		case strings.HasSuffix(name, "/directional_irradiance_sh2_lum.vtex"):
			out.Direction = name + "_c"
		case strings.HasSuffix(name, "/direct_light_shadows.vtex"):
			out.Shadows = name + "_c"
		}
	}

	// Without the irradiance there is nothing to draw.
	if out.Irradiance == "" {
		return nil
	}
	return out
}

// runtimeLight returns the light an entity's values describe, or nil for a
// light the game does not draw at runtime.
func runtimeLight(class string, values entity) *Light {
	// Keep the lights drawn at runtime; the rest are baked, or off.
	mode := values.number("directlight")
	if values["enabled"] == false || values["enabled"] == "0" || mode != directDynamic && mode != directStationary {
		return nil
	}

	// Pick the light's kind by its class. The physical classes give brightness
	// in stops and dim with the square of the distance. The older ones give it
	// as a factor and name how they dim.
	light := &Light{Kind: Light_KIND_POINT, Inner: 180, Outer: 180, Attenuation: []float32{0, 0, 1 / (lightUnit * lightUnit)}}
	brightness := values.number("brightness")
	switch class {
	case "light_environment":
		light.Kind = Light_KIND_SUN
	case "light_omni":
		light.Attenuation = attenuation(values)
	case "light_spot":
		light.Attenuation = attenuation(values)
		light.Inner = float32(values.number("innerconeangle"))
		light.Outer = float32(values.number("outerconeangle"))
	case "light_omni2":
		brightness = math.Exp2(brightness)
		light.Inner = values.float("inner_angle", 180)
		light.Outer = values.float("outer_angle", 180)
	case "light_barn", "light_rect":
		brightness = math.Exp2(brightness)
		light.Kind = Light_KIND_AREA
	}
	brightness *= values.numberOr("brightnessscale", 1)
	if brightness <= 0 {
		return nil
	}
	light.Color = values.linearColor("color", brightness)

	// Place it and aim it along its forward axis.
	light.Origin = values.vector("origin")
	light.Direction = forward(values.vector("angles"))
	light.Range = float32(values.number("range"))
	if light.Kind == Light_KIND_AREA {
		light.Bounds = lightBounds(values)
	}

	// Only a stationary light has a channel of baked shadows.
	if index := values.numberOr("bakedshadowindex", -1); mode == directStationary && index >= 0 {
		light.Shadow = uint32(index) + 1
	}
	return light
}

// attenuation returns how an older light dims: by the factors it names, and
// not at all short of its range when it names none. Its brightness is what
// reaches a surface, which gives back one part in pi of it.
func attenuation(values entity) []float32 {
	near, square := values.number("attenuation1"), values.number("attenuation2")
	if near <= 0 && square <= 0 {
		return []float32{math.Pi, 0, 0}
	}
	return []float32{0, float32(math.Pi * near / lightUnit), float32(math.Pi * square / (lightUnit * lightUnit))}
}

// lightBounds returns the 3x4 row-major transform from the world into the unit
// box an area light stays inside, or nil for a light without one.
func lightBounds(values entity) []float32 {
	// Read the box: its center, its half sizes and its angles.
	if values.number("precomputedfieldsvalid") == 0 {
		return nil
	}
	center, extent := values.vector("precomputedobborigin"), values.vector("precomputedobbextent")
	if len(center) != 3 || len(extent) != 3 || min(extent[0], extent[1], extent[2]) <= 0 {
		return nil
	}

	// Its axes in the world are the columns of its turn, so each row of the
	// inverse is one axis over that axis's half size.
	turn := entity{"angles": values["precomputedobbangles"]}.transform(1)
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
