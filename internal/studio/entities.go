package studio

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/paralin/modlock/source2/entitylump"
	"github.com/paralin/modlock/source2/kv3"
)

// entities reads what a world's entities add to the static geometry: props,
// lights, probe volumes, sky, fog and post processing. A lump that cannot be
// read adds nothing.
func (b *worldBuilder) entities(data map[string]any) {
	// Gather the entities, since fog names a sky that may follow it.
	var all []map[string]any
	read := func(name string) ([]byte, error) { return b.assets.archiveOf(name).ReadFile(name) }
	for _, lump := range entitylump.Lumps(data) {
		_ = entitylump.Walk(read, lump, func(values map[string]any) { all = append(all, values) })
	}

	// Take each entity by its class; one that starts disabled adds nothing.
	probes := probeSet{assets: b.assets, out: &Probes{}}
	for _, values := range all {
		if startsDisabled(values) {
			continue
		}
		class, _ := values["classname"].(string)
		switch class {
		case "light_environment", "light_omni", "light_omni2", "light_spot", "light_barn", "light_rect":
			if light := runtimeLight(class, values); light != nil {
				b.out.Lights = append(b.out.Lights, light)
			}
		case "env_combined_light_probe_volume", "env_light_probe_volume", "env_cubemap", "env_cubemap_box":
			probes.add(class, values)
		case "env_sky":
			if b.out.Sky == nil {
				b.out.Sky = b.assets.sky(values)
			}
		case "env_gradient_fog":
			if b.out.GradientFog == nil {
				b.out.GradientFog = gradientFog(values)
			}
		case "env_cubemap_fog":
			if b.out.CubemapFog == nil {
				b.out.CubemapFog = b.assets.cubemapFog(values, all)
			}
		case "env_volumetric_fog_controller":
			if b.out.VolumetricFog == nil {
				b.out.VolumetricFog = b.assets.volumetricFog(values, all)
			}
		case "post_processing_volume":
			// The master volume covers what no other does.
			if b.out.PostProcess == nil || values["master"] == true {
				b.out.PostProcess = b.assets.postProcess(values)
			}
		default:
			b.prop(class, values)
		}
	}
	b.out.Probes = probes.sorted()
}

// startsDisabled reports whether an entity waits for the game to turn it on.
func startsDisabled(values map[string]any) bool {
	return entitylump.Number(values["StartDisabled"]) != 0 || values["StartDisabled"] == "true"
}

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

// probeSet gathers a map's probe volumes, which share their textures.
type probeSet struct {
	assets *Assets
	out    *Probes
	boxes  []probeBox
}

// probeBox is a volume and what the game ranks it by.
type probeBox struct {
	volume *ProbeVolume
	level  float64
}

// add adds an entity's volume, unless the map holds neither its light nor its
// reflections.
func (p *probeSet) add(class string, values map[string]any) {
	// Place the box. A round reflection's box holds its radius.
	volume := &ProbeVolume{
		Transform: entityTransform(values, 1),
		Mins:      vector(values["box_mins"]),
		Maxs:      vector(values["box_maxs"]),
		Fade:      vector(values["edge_fade_dists"]),
	}
	if radius := float32(entitylump.Number(values["influenceradius"])); class == "env_cubemap" {
		volume.Mins = []float32{-radius, -radius, -radius}
		volume.Maxs = []float32{radius, radius, radius}
	}
	if len(volume.Mins) != 3 || len(volume.Maxs) != 3 {
		return
	}
	if len(volume.Fade) != 3 {
		volume.Fade = []float32{0, 0, 0}
	}

	// Find its grid in the light textures and its cube in the array.
	if atlas := p.texture(values["lightprobetexture"]); atlas != "" && cmp.Or(p.out.Irradiance, atlas) == atlas {
		p.out.Irradiance = atlas
		p.out.Shadows = cmp.Or(p.out.Shadows, p.texture(values["lightprobetexture_dlshd"]))
		volume.Atlas = counts(values, "light_probe_atlas_x", "light_probe_atlas_Y", "light_probe_atlas_Z")
		volume.Grid = counts(values, "light_probe_size_x", "light_probe_size_y", "light_probe_size_z")
	}
	if array := p.texture(values["cubemaptexture"]); array != "" && cmp.Or(p.out.Cubemaps, array) == array {
		p.out.Cubemaps = array
		volume.Cubemap = uint32(entitylump.Number(values["array_index"])) + 1
	}
	if len(volume.Grid) != 0 || volume.Cubemap != 0 {
		p.boxes = append(p.boxes, probeBox{volume, entitylump.Number(values["indoor_outdoor_level"])})
	}
}

// texture returns the archive path of a texture an entity names, or empty when
// no archive holds it: an entity keeps the names of textures never baked.
func (p *probeSet) texture(value any) string {
	name := asString(value) + "_c"
	if _, ok := p.assets.archiveOf(name).Size(strings.ToLower(name)); !ok {
		return ""
	}
	return name
}

// sorted returns the volumes with the one to prefer first: the higher indoor
// level, and then the smaller box, which sits inside the larger. It returns
// nil for a map without volumes.
func (p *probeSet) sorted() *Probes {
	size := func(v *ProbeVolume) float64 {
		out := 1.0
		for i := range v.Mins {
			out *= float64(v.Maxs[i] - v.Mins[i])
		}
		return out
	}
	slices.SortStableFunc(p.boxes, func(a, b probeBox) int {
		return cmp.Or(cmp.Compare(b.level, a.level), cmp.Compare(size(a.volume), size(b.volume)))
	})
	for _, box := range p.boxes {
		p.out.Volumes = append(p.out.Volumes, box.volume)
	}
	if len(p.out.Volumes) == 0 {
		return nil
	}
	return p.out
}

// sky returns the cube map an env_sky draws, or nil when its material cannot
// be read.
func (a *Assets) sky(values map[string]any) *Sky {
	// Read the material's cube map and its brightness in stops.
	material := a.material(asString(values["skyname"]))
	texture := material.Textures["g_tSkyTexture"]
	if texture == "" {
		return nil
	}
	stops := float64(material.Floats["g_flBrightnessExposureBias"] + material.Floats["g_flRenderOnlyExposureBias"])

	// Scale it by the entity's tint and brightness.
	scale := math.Exp2(stops) * entityNumberOr(values["brightnessscale"], 1)
	out := &Sky{Texture: texture, Color: linearColor(values["tint_color"], scale)}
	if angles := vector(values["angles"]); len(angles) == 3 {
		out.Yaw = angles[1]
	}
	return out
}

// gradientFog returns the fog an env_gradient_fog draws.
func gradientFog(values map[string]any) *GradientFog {
	number := func(key string, fallback float64) float32 {
		return float32(entityNumberOr(values[key], fallback))
	}
	return &GradientFog{
		Color:           linearColor(values["fogcolor"], entityNumberOr(values["fogstrength"], 1)),
		Start:           number("fogstart", 0),
		End:             number("fogend", 0),
		Falloff:         number("fogfalloffexponent", 1),
		Bottom:          number("fogstartheight", 0),
		Top:             number("fogendheight", 0),
		VerticalFalloff: number("fogverticalexponent", 1),
		Opacity:         number("fogmaxopacity", 1),
	}
}

// cubemapFog returns the fog an env_cubemap_fog draws in the colors of the sky
// or the texture it names, or nil when it names neither.
func (a *Assets) cubemapFog(values map[string]any, all []map[string]any) *CubemapFog {
	// Find the sky, and otherwise the texture.
	var sky *Sky
	name := asString(values["cubemapfogskyentity"])
	for _, other := range all {
		if name != "" && other["classname"] == "env_sky" && other["targetname"] == name {
			sky = a.sky(other)
			break
		}
	}
	if texture := asString(values["cubemapfogtexture"]); sky == nil && texture != "" {
		sky = &Sky{Texture: texture + "_c", Color: []float32{1, 1, 1}}
	}
	if sky == nil {
		return nil
	}

	// Read how it thickens.
	number := func(key string, fallback float64) float32 {
		return float32(entityNumberOr(values[key], fallback))
	}
	return &CubemapFog{
		Sky:           sky,
		Start:         number("cubemapfogstartdistance", 0),
		End:           number("cubemapfogenddistance", 0),
		Falloff:       number("cubemapfogfalloffexponent", 1),
		HeightStart:   number("cubemapfogheightstart", 0),
		HeightWidth:   number("cubemapfogheightwidth", 0),
		HeightFalloff: number("cubemapfogheightexponent", 1),
		Blur:          number("cubemapfoglodbiase", 0),
	}
}

// volumetricFog returns the haze an env_volumetric_fog_controller lights with
// its baked light in the map's fog volumes, or nil when it uses no baked light
// or no archive holds it.
func (a *Assets) volumetricFog(values map[string]any, all []map[string]any) *VolumetricFog {
	// Find the baked light and the box it fills.
	name := asString(values["fogirradiancevolume"]) + "_c"
	_, baked := a.archiveOf(name).Size(strings.ToLower(name))
	origin, mins, maxs := vector(values["origin"]), vector(values["box_mins"]), vector(values["box_maxs"])
	if entitylump.Number(values["IndirectEnabled"]) == 0 || !baked || len(origin) != 3 || len(mins) != 3 || len(maxs) != 3 {
		return nil
	}
	for i, at := range origin {
		mins[i] += at
		maxs[i] += at
	}

	// Read the haze, then the volumes it hangs in, in the game's order.
	number := func(key string, fallback float64) float32 {
		return float32(entityNumberOr(values[key], fallback))
	}
	out := &VolumetricFog{
		Irradiance:   name,
		Mins:         mins,
		Maxs:         maxs,
		Strength:     number("FogStrength", 1),
		Color:        linearColor(values["TintColor"], 1),
		Indirect:     number("IndirectStrength", 1),
		DrawDistance: number("DrawDistance", 0),
		FadeStart:    number("FadeInStart", 0),
		FadeEnd:      number("FadeInEnd", 0),
	}
	for _, other := range all {
		if other["classname"] == "env_volumetric_fog_volume" && !startsDisabled(other) {
			if volume := fogVolume(other); volume != nil {
				out.Volumes = append(out.Volumes, volume)
			}
		}
	}
	if len(out.Volumes) == 0 {
		return nil
	}
	return out
}

// fogVolume returns the box of haze an env_volumetric_fog_volume holds, or nil
// for one without a box.
func fogVolume(values map[string]any) *FogVolume {
	number := func(key string, fallback float64) float32 {
		return float32(entityNumberOr(values[key], fallback))
	}
	out := &FogVolume{
		Transform: entityTransform(values, 1),
		Mins:      vector(values["box_mins"]),
		Maxs:      vector(values["box_maxs"]),
		Shape:     FogVolume_Shape(number("Shape", 0)),
		Falloff:   number("FalloffExponent", 1),
		Strength:  number("FogStrength", 1),
		Relit:     entitylump.Number(values["OverrideFogIndirectStrength"]) != 0,
		Indirect:  number("FogIndirectStrength", 1),
		Depth:     number("HeightFogDepth", 0),
		EdgeWidth: number("HeightFogEdgeWidth", 0),
	}
	if entitylump.Number(values["OverrideTintColor"]) != 0 {
		out.Color = linearColor(values["TintColor"], 1)
	}
	if len(out.Mins) != 3 || len(out.Maxs) != 3 {
		return nil
	}
	return out
}

// postProcess returns what a post processing volume sets: its exposure, and
// the curve, bloom and color lookup of the resource it names.
func (a *Assets) postProcess(values map[string]any) *PostProcess {
	out := &PostProcess{Exposure: exposure(values)}

	// Read the resource it names; without one the engine's own curve stands.
	_, blocks, err := a.read(asString(values["postprocessing"]) + "_c")
	if err != nil {
		return out
	}
	data, err := decodeTag(blocks, "DATA")
	if err != nil {
		return out
	}

	// Take the tone curve and the bloom.
	field := func(object map[string]any, key string) float32 { return float32(kv3.Number(object[key])) }
	if tone, _ := data["m_toneMapParams"].(map[string]any); data["m_bHasTonemapParams"] == true {
		out.Tonemap = &Tonemap{
			ExposureBias:     field(tone, "m_flExposureBias"),
			ShoulderStrength: field(tone, "m_flShoulderStrength"),
			LinearStrength:   field(tone, "m_flLinearStrength"),
			LinearAngle:      field(tone, "m_flLinearAngle"),
			ToeStrength:      field(tone, "m_flToeStrength"),
			ToeNum:           field(tone, "m_flToeNum"),
			ToeDenom:         field(tone, "m_flToeDenom"),
			WhitePoint:       field(tone, "m_flWhitePoint"),
		}
	}
	if bloom, _ := data["m_bloomParams"].(map[string]any); data["m_bHasBloomParams"] == true {
		out.Bloom = &Bloom{
			Strength:  field(bloom, "m_flComputeBloomStrength"),
			Threshold: field(bloom, "m_flComputeBloomThreshold"),
			Radius:    field(bloom, "m_flComputeBloomRadius"),
		}
	}

	// Take the color lookup cube when the resource turns it on.
	size := int(kv3.Number(data["m_nColorCorrectionVolumeDim"]))
	if lut, _ := data["m_colorCorrectionVolumeData"].(kv3.Blob); data["m_bHasColorCorrection"] == true && size > 0 && len(lut.Data) == size*size*size*4 {
		out.LutSize, out.Lut = uint32(size), lut.Data
	}
	return out
}

// exposure returns the stops a post processing volume brightens its frame by.
func exposure(values map[string]any) float32 {
	// The game measures the frame and keeps its exposure between two limits,
	// so take the point between them nearest to none. Older maps give the
	// limits as factors instead of stops.
	limit := func(stops, factor string) float64 {
		if values[stops] != nil {
			return entitylump.Number(values[stops])
		}
		return math.Log2(max(entityNumberOr(values[factor], 1), 1.0/1024))
	}
	low, high := limit("minlogexposure", "minexposure"), limit("maxlogexposure", "maxexposure")
	return float32(min(max(0, low), max(low, high)) + entitylump.Number(values["exposurecompensation"]))
}

// entityTransform returns an entity's 3x4 row-major transform into the world,
// from its origin, Source angles and scales, times scale.
func entityTransform(values map[string]any, scale float64) []float32 {
	// Read the scales, where a missing or zero one leaves the size alone.
	scales := [3]float64{scale, scale, scale}
	for i, v := range vector(values["scales"]) {
		if i < 3 && v != 0 {
			scales[i] *= float64(v)
		}
	}

	// Turn by yaw, then pitch, then roll.
	var sin, cos [3]float64
	for i, angle := range vector(values["angles"]) {
		if i < 3 {
			sin[i], cos[i] = math.Sincos(float64(angle) * math.Pi / 180)
		}
	}
	if len(vector(values["angles"])) == 0 {
		cos = [3]float64{1, 1, 1}
	}
	sp, sy, sr, cp, cy, cr := sin[0], sin[1], sin[2], cos[0], cos[1], cos[2]
	turn := [3][3]float64{
		{cp * cy, sr*sp*cy - cr*sy, cr*sp*cy + sr*sy},
		{cp * sy, sr*sp*sy + cr*cy, cr*sp*sy - sr*cy},
		{-sp, sr * cp, cr * cp},
	}

	// Scale the axes and move to the origin.
	origin := vector(values["origin"])
	var out []float32
	for row := range 3 {
		for axis := range 3 {
			out = append(out, float32(turn[row][axis]*scales[axis]))
		}
		at := float32(0)
		if row < len(origin) {
			at = origin[row]
		}
		out = append(out, at)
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

// entityColor returns an entity's sRGB color of bytes as fractions, or nil for
// white and for an entity without one.
func entityColor(value any) []float32 {
	color := vector(value)
	if len(color) < 3 || color[0] == 255 && color[1] == 255 && color[2] == 255 {
		return nil
	}
	return []float32{color[0] / 255, color[1] / 255, color[2] / 255}
}

// linearColor returns an entity's sRGB color of bytes as linear light times
// scale, and white for an entity without one.
func linearColor(value any, scale float64) []float32 {
	color := vector(value)
	out := []float32{float32(scale), float32(scale), float32(scale)}
	for i := range min(len(color), 3) {
		out[i] = float32(linear(float64(color[i])/255) * scale)
	}
	return out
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

// counts returns the values of the keys as whole numbers.
func counts(values map[string]any, keys ...string) []uint32 {
	out := make([]uint32, len(keys))
	for i, key := range keys {
		out[i] = uint32(max(entitylump.Number(values[key]), 0))
	}
	return out
}

// asString returns a decoded value as text, or empty for any other kind.
func asString(value any) string {
	text, _ := value.(string)
	return text
}
