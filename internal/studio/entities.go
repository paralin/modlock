package studio

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/paralin/modlock/source2/entitylump"
	"github.com/paralin/modlock/source2/kv3"
)

// breakables is the game's table of subclasses, which gives the model of a
// prop that an entity names only by its subclass.
const breakables = "scripts/misc.vdata_c"

// entities reads what a world's entities add to the static geometry: props,
// lights, probe volumes, sky, fog and post processing. A lump that cannot be
// read adds nothing.
func (b *worldBuilder) entities(data fields) {
	// Gather the entities, since fog names a sky that may follow it.
	var all []entity
	read := func(name string) ([]byte, error) { return b.assets.archiveOf(name).ReadFile(name) }
	for _, lump := range entitylump.Lumps(data) {
		_ = entitylump.Walk(read, lump, func(values map[string]any) { all = append(all, values) })
	}

	// Take each entity by its class; one that starts disabled adds nothing.
	probes := probeSet{assets: b.assets, out: &Probes{}}
	var post entity
	for _, values := range all {
		if values.startsDisabled() {
			continue
		}
		class := values.text("classname")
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
			if post == nil || values["master"] == true {
				post = values
			}
		default:
			b.prop(class, values)
		}
	}
	b.out.Probes = probes.sorted()
	if post != nil {
		b.out.PostProcess = b.assets.postProcess(post)
	}
}

// prop places the model an entity spawns, in the skin and color it names. An
// entity without a model, or one the game hides, adds nothing.
func (b *worldBuilder) prop(class string, values entity) {
	// Find the model on the entity, or on the subclass it names.
	name, scale := values.text("model"), 1.0
	if name == "" {
		name, scale = b.subclassModel(class, values.text("subclass_name"))
	}
	if name == "" || values["rendermode"] == "kRenderNone" || values.numberOr("renderamt", 255) == 0 {
		return
	}

	// Place it, in its color.
	placement := &Placement{
		Model:     b.model(name),
		Transform: values.transform(scale),
		Tint:      values.color("rendercolor"),
		Entity:    class,
	}
	b.out.Placements = append(b.out.Placements, placement)

	// Swap the materials of the skin it wears.
	for call, material := range b.assets.skin(name+"_c", values.text("skin")) {
		b.override(placement, call, material)
	}
}

// subclassModel returns the model and scale the game's data gives a breakable
// prop's subclass, or no name for any other.
func (b *worldBuilder) subclassModel(class, subclass string) (string, float64) {
	// Read the table once, the first time a prop needs it.
	if !strings.HasPrefix(class, "citadel_breakable_prop") || subclass == "" {
		return "", 1
	}
	if b.subclasses == nil {
		b.subclasses = fields{}
		if table, _, err := b.assets.readData(breakables); err == nil && table != nil {
			b.subclasses = table
		}
	}

	// A compiled table repeats what each entry inherits.
	entry := b.subclasses.object(subclass)
	return entry.text("m_hModel"), entity(entry).numberOr("m_flModelScale", 1)
}

// skin returns the materials a model's draw calls take in the named material
// group, by the call's index across the model's meshes, or nothing for the
// default group and for a group the model does not have.
func (a *Assets) skin(model, skin string) map[uint32]string {
	// Read the groups; the first is the one the draw calls name.
	if skin == "" || skin == "default" || skin == "0" {
		return nil
	}
	data, blocks, err := a.readData(model)
	if err != nil {
		return nil
	}
	groups := data.objects("m_materialGroups")
	at := slices.IndexFunc(groups, func(group fields) bool {
		return strings.EqualFold(cmp.Or(group.text("m_name"), "default"), skin)
	})
	if at < 1 {
		return nil
	}

	// Map each default material to the one that takes its place.
	from, to := groups[0].list("m_materials"), groups[at].list("m_materials")
	swaps := map[string]string{}
	for i := range min(len(from), len(to)) {
		if f, t := asString(from[i]), asString(to[i]); f != "" && t != "" && f != t {
			swaps[f] = t
		}
	}

	// Name the swapped material of each draw call.
	found, err := meshes(blocks)
	if err != nil {
		return nil
	}
	out := map[uint32]string{}
	call := uint32(0)
	for _, m := range found {
		for _, draw := range m.desc.DrawCalls {
			if material, ok := swaps[draw.Material]; ok {
				out[call] = material
			}
			call++
		}
	}
	return out
}

// baked returns the archive path of a texture an entity names, or empty when no
// archive holds it: an entity keeps the names of textures never baked.
func (a *Assets) baked(name string) string {
	name += "_c"
	if _, ok := a.archiveOf(name).Size(strings.ToLower(name)); !ok {
		return ""
	}
	return name
}

// probeSet gathers a map's probe volumes, which share their textures.
type probeSet struct {
	// assets holds the textures.
	assets *Assets
	// out names the shared textures.
	out *Probes
	// boxes are the volumes, unsorted.
	boxes []probeBox
}

// probeBox is a volume and what the game ranks it by.
type probeBox struct {
	// volume is the box.
	volume *ProbeVolume
	// level is its indoor level.
	level float64
}

// add adds an entity's volume, unless the map holds neither its light nor its
// reflections.
func (p *probeSet) add(class string, values entity) {
	// Place the box. A round reflection's box holds its radius.
	mins, maxs, ok := values.box()
	if class == "env_cubemap" {
		radius := float32(values.number("influenceradius"))
		mins, maxs, ok = []float32{-radius, -radius, -radius}, []float32{radius, radius, radius}, true
	}
	if !ok {
		return
	}
	volume := &ProbeVolume{Transform: values.transform(1), Mins: mins, Maxs: maxs, Fade: values.vector("edge_fade_dists")}
	if len(volume.Fade) != 3 {
		volume.Fade = []float32{0, 0, 0}
	}

	// Find its grid in the light textures and its cube in the array.
	if atlas := p.assets.baked(values.text("lightprobetexture")); atlas != "" && cmp.Or(p.out.Irradiance, atlas) == atlas {
		p.out.Irradiance = atlas
		p.out.Shadows = cmp.Or(p.out.Shadows, p.assets.baked(values.text("lightprobetexture_dlshd")))
		volume.Atlas = values.counts("light_probe_atlas_x", "light_probe_atlas_Y", "light_probe_atlas_Z")
		volume.Grid = values.counts("light_probe_size_x", "light_probe_size_y", "light_probe_size_z")
	}
	if array := p.assets.baked(values.text("cubemaptexture")); array != "" && cmp.Or(p.out.Cubemaps, array) == array {
		p.out.Cubemaps = array
		volume.Cubemap = uint32(values.number("array_index")) + 1
	}
	if len(volume.Grid) != 0 || volume.Cubemap != 0 {
		p.boxes = append(p.boxes, probeBox{volume, values.number("indoor_outdoor_level")})
	}
}

// sorted returns the volumes with the one to prefer first: the higher indoor
// level, and then the smaller box, which sits inside the larger. It returns
// nil for a map without volumes.
func (p *probeSet) sorted() *Probes {
	// Rank the boxes by level, then size.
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

	// List them.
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
func (a *Assets) sky(values entity) *Sky {
	// Read the material's cube map and its brightness in stops.
	material := a.material(values.text("skyname"))
	texture := material.Textures["g_tSkyTexture"]
	if texture == "" {
		return nil
	}
	stops := float64(material.Floats["g_flBrightnessExposureBias"] + material.Floats["g_flRenderOnlyExposureBias"])

	// Scale it by the entity's tint and brightness.
	scale := math.Exp2(stops) * values.numberOr("brightnessscale", 1)
	out := &Sky{Texture: texture, Color: values.linearColor("tint_color", scale)}
	if angles := values.vector("angles"); len(angles) == 3 {
		out.Yaw = angles[1]
	}
	return out
}

// gradientFog returns the fog an env_gradient_fog draws.
func gradientFog(values entity) *GradientFog {
	return &GradientFog{
		Color:           values.linearColor("fogcolor", values.numberOr("fogstrength", 1)),
		Start:           values.float("fogstart", 0),
		End:             values.float("fogend", 0),
		Falloff:         values.float("fogfalloffexponent", 1),
		Bottom:          values.float("fogstartheight", 0),
		Top:             values.float("fogendheight", 0),
		VerticalFalloff: values.float("fogverticalexponent", 1),
		Opacity:         values.float("fogmaxopacity", 1),
	}
}

// cubemapFog returns the fog an env_cubemap_fog draws in the colors of the sky
// or the texture it names, or nil when it names neither.
func (a *Assets) cubemapFog(values entity, all []entity) *CubemapFog {
	// Find the sky, and otherwise the texture.
	var sky *Sky
	name := values.text("cubemapfogskyentity")
	for _, other := range all {
		if name != "" && other["classname"] == "env_sky" && other["targetname"] == name {
			sky = a.sky(other)
			break
		}
	}
	if texture := values.text("cubemapfogtexture"); sky == nil && texture != "" {
		sky = &Sky{Texture: texture + "_c", Color: []float32{1, 1, 1}}
	}
	if sky == nil {
		return nil
	}

	// Read how it thickens.
	return &CubemapFog{
		Sky:           sky,
		Start:         values.float("cubemapfogstartdistance", 0),
		End:           values.float("cubemapfogenddistance", 0),
		Falloff:       values.float("cubemapfogfalloffexponent", 1),
		HeightStart:   values.float("cubemapfogheightstart", 0),
		HeightWidth:   values.float("cubemapfogheightwidth", 0),
		HeightFalloff: values.float("cubemapfogheightexponent", 1),
		Blur:          values.float("cubemapfoglodbiase", 0),
	}
}

// volumetricFog returns the haze an env_volumetric_fog_controller lights with
// its baked light in the map's fog volumes, or nil when it uses no baked light
// or no archive holds it.
func (a *Assets) volumetricFog(values entity, all []entity) *VolumetricFog {
	// Find the baked light and the box it fills.
	irradiance, origin := a.baked(values.text("fogirradiancevolume")), values.vector("origin")
	mins, maxs, ok := values.box()
	if values.number("IndirectEnabled") == 0 || irradiance == "" || len(origin) != 3 || !ok {
		return nil
	}
	for i, at := range origin {
		mins[i] += at
		maxs[i] += at
	}

	// Read the haze, then the volumes it hangs in, in the game's order.
	out := &VolumetricFog{
		Irradiance:   irradiance,
		Mins:         mins,
		Maxs:         maxs,
		Strength:     values.float("FogStrength", 1),
		Color:        values.linearColor("TintColor", 1),
		Indirect:     values.float("IndirectStrength", 1),
		DrawDistance: values.float("DrawDistance", 0),
		FadeStart:    values.float("FadeInStart", 0),
		FadeEnd:      values.float("FadeInEnd", 0),
	}
	for _, other := range all {
		if other["classname"] == "env_volumetric_fog_volume" && !other.startsDisabled() {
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
func fogVolume(values entity) *FogVolume {
	// Read the box and the haze in it.
	mins, maxs, ok := values.box()
	if !ok {
		return nil
	}
	out := &FogVolume{
		Transform: values.transform(1),
		Mins:      mins,
		Maxs:      maxs,
		Shape:     FogVolume_Shape(values.float("Shape", 0)),
		Falloff:   values.float("FalloffExponent", 1),
		Strength:  values.float("FogStrength", 1),
		Relit:     values.number("OverrideFogIndirectStrength") != 0,
		Indirect:  values.float("FogIndirectStrength", 1),
		Depth:     values.float("HeightFogDepth", 0),
		EdgeWidth: values.float("HeightFogEdgeWidth", 0),
	}

	// The compiler keeps an unused color.
	if values.number("OverrideTintColor") != 0 {
		out.Color = values.linearColor("TintColor", 1)
	}
	return out
}

// postProcess returns what a post processing volume sets: its exposure, and
// the curve, bloom and color lookup of the resource it names.
func (a *Assets) postProcess(values entity) *PostProcess {
	// Read the resource it names; without one the engine's own curve stands.
	out := &PostProcess{Exposure: exposure(values)}
	data, _, err := a.readData(values.text("postprocessing") + "_c")
	if err != nil {
		return out
	}

	// Take the tone curve and the bloom.
	if tone := entity(data.object("m_toneMapParams")); data.is("m_bHasTonemapParams") {
		out.Tonemap = &Tonemap{
			ExposureBias:     tone.float("m_flExposureBias", 0),
			ShoulderStrength: tone.float("m_flShoulderStrength", 0),
			LinearStrength:   tone.float("m_flLinearStrength", 0),
			LinearAngle:      tone.float("m_flLinearAngle", 0),
			ToeStrength:      tone.float("m_flToeStrength", 0),
			ToeNum:           tone.float("m_flToeNum", 0),
			ToeDenom:         tone.float("m_flToeDenom", 0),
			WhitePoint:       tone.float("m_flWhitePoint", 0),
		}
	}
	if bloom := entity(data.object("m_bloomParams")); data.is("m_bHasBloomParams") {
		out.Bloom = &Bloom{
			Strength:  bloom.float("m_flComputeBloomStrength", 0),
			Threshold: bloom.float("m_flComputeBloomThreshold", 0),
			Radius:    bloom.float("m_flComputeBloomRadius", 0),
		}
	}

	// Take the color lookup cube when the resource turns it on.
	size := int(data.number("m_nColorCorrectionVolumeDim"))
	if lut, _ := data["m_colorCorrectionVolumeData"].(kv3.Blob); data.is("m_bHasColorCorrection") && size > 0 && len(lut.Data) == size*size*size*4 {
		out.LutSize, out.Lut = uint32(size), lut.Data
	}
	return out
}

// exposure returns the stops a post processing volume brightens its frame by.
func exposure(values entity) float32 {
	// The game measures the frame and keeps its exposure between two limits,
	// so take the point between them nearest to none. Older maps give the
	// limits as factors instead of stops.
	limit := func(stops, factor string) float64 {
		if values[stops] != nil {
			return values.number(stops)
		}
		return math.Log2(max(values.numberOr(factor, 1), 1.0/1024))
	}
	low, high := limit("minlogexposure", "minexposure"), limit("maxlogexposure", "maxexposure")
	return float32(min(max(0, low), max(low, high)) + values.number("exposurecompensation"))
}
