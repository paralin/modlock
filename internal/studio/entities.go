package studio

import (
	"cmp"
	"math"
	"slices"

	"github.com/paralin/modlock/internal/studio/entity"
	"github.com/paralin/modlock/source2/entitylump"
	"github.com/paralin/modlock/source2/kv3"
)

// entities reads what a world's entities add to the static geometry: props,
// lights, probe volumes, sky, fog and post processing. A lump that cannot be
// read adds nothing.
func (b *worldBuilder) entities(data map[string]any) {
	// Gather the entities, since fog names a sky that may follow it.
	var all []entity.Values
	read := func(name string) ([]byte, error) { return b.assets.archiveOf(name).ReadFile(name) }
	for _, lump := range entitylump.Lumps(data) {
		_ = entitylump.Walk(read, lump, func(values map[string]any) { all = append(all, values) })
	}

	// Take each entity by its class; one that starts disabled adds nothing.
	probes := probeSet{assets: b.assets, out: &Probes{}}
	for _, values := range all {
		if values.StartsDisabled() {
			continue
		}
		class := values.Class()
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
			// The master volume covers what no other does, so it wins.
			if values["master"] == true {
				b.out.PostProcess = b.assets.postProcess(values)
			}
			if b.out.PostProcess == nil {
				b.out.PostProcess = b.assets.postProcess(values)
			}
		default:
			b.prop(class, values)
		}
	}
	b.out.Probes = probes.sorted()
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
func runtimeLight(class string, values entity.Values) *Light {
	// Keep the lights drawn at runtime; the rest are baked, or off.
	mode := values.Number("directlight", 0)
	if values["enabled"] == false || values["enabled"] == "0" || mode != directDynamic && mode != directStationary {
		return nil
	}

	// Pick the light's kind by its class. The physical classes give brightness
	// in stops and dim with the square of the distance. The older ones give it
	// as a factor and name how they dim.
	light := &Light{Kind: Light_KIND_POINT, Inner: 180, Outer: 180, Attenuation: []float32{0, 0, 1 / (lightUnit * lightUnit)}}
	brightness := values.Number("brightness", 0)
	switch class {
	case "light_environment":
		light.Kind = Light_KIND_SUN
	case "light_omni":
		light.Attenuation = attenuation(values)
	case "light_spot":
		light.Attenuation = attenuation(values)
		light.Inner = values.Float("innerconeangle", 0)
		light.Outer = values.Float("outerconeangle", 0)
	case "light_omni2":
		brightness = math.Exp2(brightness)
		light.Inner = values.Float("inner_angle", 180)
		light.Outer = values.Float("outer_angle", 180)
	case "light_barn", "light_rect":
		brightness = math.Exp2(brightness)
		light.Kind = Light_KIND_AREA
	}
	brightness *= values.Number("brightnessscale", 1)
	if brightness <= 0 {
		return nil
	}
	light.Color = values.Light("color", brightness)

	// Place it and aim it along its forward axis. Only area lights use the
	// precomputed OBB as their falloff box; spot and omni lights bound by
	// range and cone.
	light.Origin = values.Vector("origin")
	light.Direction = values.Forward()
	light.Range = values.Float("range", 0)
	if light.Kind == Light_KIND_AREA {
		light.Bounds = lightBounds(values)
	}

	// Only a stationary light has a channel of baked shadows.
	if index := values.Number("bakedshadowindex", -1); mode == directStationary && index >= 0 {
		light.Shadow = uint32(index) + 1
	}
	return light
}

// attenuation returns how an older light dims: by the factors it names, and
// not at all short of its range when it names none. Its brightness is what
// reaches a surface, which gives back one part in pi of it.
func attenuation(values entity.Values) []float32 {
	near, square := values.Number("attenuation1", 0), values.Number("attenuation2", 0)
	if near <= 0 && square <= 0 {
		return []float32{math.Pi, 0, 0}
	}
	return []float32{0, float32(math.Pi * near / lightUnit), float32(math.Pi * square / (lightUnit * lightUnit))}
}

// lightBounds returns the 3x4 row-major transform from the world into the unit
// box an area light stays inside, or nil for a light without one.
func lightBounds(values entity.Values) []float32 {
	// Read the box: its center, its half sizes and its angles.
	if values.Number("precomputedfieldsvalid", 0) == 0 {
		return nil
	}
	center, extent := values.Vector("precomputedobborigin"), values.Vector("precomputedobbextent")
	if len(center) != 3 || len(extent) != 3 || min(extent[0], extent[1], extent[2]) <= 0 {
		return nil
	}

	// Its axes in the world are the columns of its turn, so each row of the
	// inverse is one axis over that axis's half size.
	turn := entity.Values{"angles": values["precomputedobbangles"]}.Transform(1)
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
func (p *probeSet) add(class string, values entity.Values) {
	// Place the box. A round reflection's box holds its radius.
	volume := &ProbeVolume{
		Transform: values.Transform(1),
		Mins:      values.Vector("box_mins"),
		Maxs:      values.Vector("box_maxs"),
		Fade:      values.Vector("edge_fade_dists"),
	}
	if radius := values.Float("influenceradius", 0); class == "env_cubemap" {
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
	if atlas := p.texture(values.Text("lightprobetexture")); atlas != "" && cmp.Or(p.out.Irradiance, atlas) == atlas {
		p.out.Irradiance = atlas
		p.out.Shadows = cmp.Or(p.out.Shadows, p.texture(values.Text("lightprobetexture_dlshd")))
		volume.Atlas = values.Counts("light_probe_atlas_x", "light_probe_atlas_Y", "light_probe_atlas_Z")
		volume.Grid = values.Counts("light_probe_size_x", "light_probe_size_y", "light_probe_size_z")
	}
	if array := p.texture(values.Text("cubemaptexture")); array != "" && cmp.Or(p.out.Cubemaps, array) == array {
		p.out.Cubemaps = array
		volume.Cubemap = uint32(values.Number("array_index", 0)) + 1
	}
	if len(volume.Grid) != 0 || volume.Cubemap != 0 {
		p.boxes = append(p.boxes, probeBox{volume, values.Number("indoor_outdoor_level", 0)})
	}
}

// texture returns the archive path of a texture an entity names, or empty when
// no archive holds it: an entity keeps the names of textures never baked.
func (p *probeSet) texture(name string) string {
	name += "_c"
	if !p.assets.holds(name) {
		return ""
	}
	return name
}

// sorted returns the volumes with the one to prefer first: the higher indoor
// level, and then the smaller box, which sits inside the larger. It returns
// nil for a map without volumes.
func (p *probeSet) sorted() *Probes {
	// Sort them.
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

	// List them in that order.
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
func (a *Assets) sky(values entity.Values) *Sky {
	// Read the material's cube map and its brightness in stops.
	material := a.material(values.Text("skyname"))
	texture := material.Textures["g_tSkyTexture"]
	if texture == "" {
		return nil
	}
	stops := float64(material.Floats["g_flBrightnessExposureBias"] + material.Floats["g_flRenderOnlyExposureBias"])

	// Scale it by the entity's tint and brightness.
	scale := math.Exp2(stops) * values.Number("brightnessscale", 1)
	out := &Sky{Texture: texture, Color: values.Light("tint_color", scale)}
	if angles := values.Vector("angles"); len(angles) == 3 {
		out.Yaw = angles[1]
	}
	return out
}

// gradientFog returns the fog an env_gradient_fog draws.
func gradientFog(values entity.Values) *GradientFog {
	return &GradientFog{
		Color:           values.Light("fogcolor", values.Number("fogstrength", 1)),
		Start:           values.Float("fogstart", 0),
		End:             values.Float("fogend", 0),
		Falloff:         values.Float("fogfalloffexponent", 1),
		Bottom:          values.Float("fogstartheight", 0),
		Top:             values.Float("fogendheight", 0),
		VerticalFalloff: values.Float("fogverticalexponent", 1),
		Opacity:         values.Float("fogmaxopacity", 1),
	}
}

// cubemapFog returns the fog an env_cubemap_fog draws in the colors of the sky
// or the texture it names, or nil when it names neither.
func (a *Assets) cubemapFog(values entity.Values, all []entity.Values) *CubemapFog {
	// Find the sky, and otherwise the texture.
	var sky *Sky
	name := values.Text("cubemapfogskyentity")
	for _, other := range all {
		if name != "" && other.Class() == "env_sky" && other["targetname"] == name {
			sky = a.sky(other)
			break
		}
	}
	if texture := values.Text("cubemapfogtexture"); sky == nil && texture != "" {
		sky = &Sky{Texture: texture + "_c", Color: []float32{1, 1, 1}}
	}
	if sky == nil {
		return nil
	}

	// Read how it thickens.
	return &CubemapFog{
		Sky:           sky,
		Start:         values.Float("cubemapfogstartdistance", 0),
		End:           values.Float("cubemapfogenddistance", 0),
		Falloff:       values.Float("cubemapfogfalloffexponent", 1),
		HeightStart:   values.Float("cubemapfogheightstart", 0),
		HeightWidth:   values.Float("cubemapfogheightwidth", 0),
		HeightFalloff: values.Float("cubemapfogheightexponent", 1),
		Blur:          values.Float("cubemapfoglodbiase", 0),
	}
}

// volumetricFog returns the haze an env_volumetric_fog_controller lights with
// its baked light in the map's fog volumes, or nil when it uses no baked light
// or no archive holds it.
func (a *Assets) volumetricFog(values entity.Values, all []entity.Values) *VolumetricFog {
	// Find the baked light and the box it fills.
	name := values.Text("fogirradiancevolume") + "_c"
	origin, mins, maxs := values.Vector("origin"), values.Vector("box_mins"), values.Vector("box_maxs")
	if values.Number("IndirectEnabled", 0) == 0 || !a.holds(name) || len(origin) != 3 || len(mins) != 3 || len(maxs) != 3 {
		return nil
	}
	for i, at := range origin {
		mins[i] += at
		maxs[i] += at
	}

	// Read the haze, then the volumes it hangs in, in the game's order.
	out := &VolumetricFog{
		Irradiance:   name,
		Mins:         mins,
		Maxs:         maxs,
		Strength:     values.Float("FogStrength", 1),
		Color:        values.Light("TintColor", 1),
		Indirect:     values.Float("IndirectStrength", 1),
		DrawDistance: values.Float("DrawDistance", 0),
		FadeStart:    values.Float("FadeInStart", 0),
		FadeEnd:      values.Float("FadeInEnd", 0),
	}
	for _, other := range all {
		if other.Class() == "env_volumetric_fog_volume" && !other.StartsDisabled() {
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
func fogVolume(values entity.Values) *FogVolume {
	out := &FogVolume{
		Transform: values.Transform(1),
		Mins:      values.Vector("box_mins"),
		Maxs:      values.Vector("box_maxs"),
		Shape:     FogVolume_Shape(values.Float("Shape", 0)),
		Falloff:   values.Float("FalloffExponent", 1),
		Strength:  values.Float("FogStrength", 1),
		Relit:     values.Number("OverrideFogIndirectStrength", 0) != 0,
		Indirect:  values.Float("FogIndirectStrength", 1),
		Depth:     values.Float("HeightFogDepth", 0),
		EdgeWidth: values.Float("HeightFogEdgeWidth", 0),
	}
	if values.Number("OverrideTintColor", 0) != 0 {
		out.Color = values.Light("TintColor", 1)
	}
	if len(out.Mins) != 3 || len(out.Maxs) != 3 {
		return nil
	}
	return out
}

// postProcess returns what a post processing volume sets: its exposure, and
// the curve, bloom and color lookup of the resource it names.
func (a *Assets) postProcess(values entity.Values) *PostProcess {
	// Read the resource it names; without one the engine's own curve stands.
	out := &PostProcess{Exposure: exposure(values)}
	data, err := a.readData(values.Text("postprocessing") + "_c")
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
func exposure(values entity.Values) float32 {
	// The game measures the frame and keeps its exposure between two limits,
	// so take the point between them nearest to none. Older maps give the
	// limits as factors instead of stops.
	limit := func(stops, factor string) float64 {
		if values[stops] != nil {
			return values.Number(stops, 0)
		}
		return math.Log2(max(values.Number(factor, 1), 1.0/1024))
	}
	low, high := limit("minlogexposure", "minexposure"), limit("maxlogexposure", "maxexposure")
	return float32(min(max(0, low), max(low, high)) + values.Number("exposurecompensation", 0))
}
