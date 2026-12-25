package studio

import (
	"net/http"
	"slices"
	"strings"

	"github.com/paralin/modlock/internal/studio/entity"
	"github.com/paralin/modlock/source2/kv3"
)

// world answers a compiled map's World: every model its world nodes place,
// read from the map's world.vwrld_c and each node it names, and what its
// entities add.
func (a *Assets) world(w http.ResponseWriter, r *http.Request) {
	// Read the world's list of nodes.
	blocks, err := a.read(r.PathValue("name"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	data, err := decodeTag(blocks, "DATA")
	if err != nil {
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}

	// Place each node's scene objects and aggregates; a node that cannot be
	// read is left out.
	b := worldBuilder{assets: a, out: &World{Materials: map[string]*Material{}}, models: map[string]uint32{}}
	for _, item := range kv3.List(data["m_worldNodes"]) {
		node, _ := item.(map[string]any)
		prefix, _ := node["m_worldNodePrefix"].(string)
		if prefix == "" {
			continue
		}
		if placed, err := a.readData(strings.ReplaceAll(prefix, "\\", "/") + ".vwnod_c"); err == nil {
			b.node(placed)
		}
	}
	b.out.Lighting = lighting(data)
	b.entities(data)
	writeMessage(w, b.out)
}

// worldBuilder gathers a World from its nodes, naming each model once.
type worldBuilder struct {
	assets *Assets
	out    *World
	models map[string]uint32

	// subclasses is the game's table of breakable props, read on first use.
	subclasses map[string]any
}

// model returns the index in World.models of the model a node names
// without its _c suffix.
func (b *worldBuilder) model(name string) uint32 {
	name += "_c"
	index, ok := b.models[name]
	if !ok {
		index = uint32(len(b.out.Models))
		b.models[name] = index
		b.out.Models = append(b.out.Models, name)
	}
	return index
}

// bakedGeometry is the object flag of a mesh the bake gave lightmap
// coordinates.
const bakedGeometry = 0x20000

// lightmapped returns whether an object's flags put it in the lightmaps. A map
// compiled before the flag existed marks no object, and its node says so.
func lightmapped(node map[string]any, flags any) bool {
	if node["m_bHasBakedGeometryFlag"] != true {
		return true
	}
	return flags == "OBJECT_TYPE_BAKED_GEOMETRY" || uint64(kv3.Number(flags))&bakedGeometry != 0
}

// node adds one world node's placements.
func (b *worldBuilder) node(data map[string]any) {
	// Scene objects draw a whole model at a transform.
	objects := kv3.List(data["m_sceneObjects"])
	placed := make([]*Placement, len(objects))
	for i, item := range objects {
		object, _ := item.(map[string]any)
		name, _ := object["m_renderableModel"].(string)
		if name == "" {
			continue
		}
		placed[i] = &Placement{
			Model:     b.model(name),
			Transform: rows(object["m_vTransform"]),
			Tint:      floats(object["m_vTintColor"], 1),

			Lightmapped: lightmapped(data, object["m_nObjectTypeFlags"]),
		}
		b.out.Placements = append(b.out.Placements, placed[i])
	}

	// Material overrides name a scene object's draw call.
	for _, item := range kv3.List(data["m_materialOverrides"]) {
		override, _ := item.(map[string]any)
		index := int(kv3.Number(override["m_nSceneObjectIndex"]))
		material, _ := override["m_pMaterial"].(string)
		if index < 0 || index >= len(placed) || placed[index] == nil || material == "" {
			continue
		}
		b.override(placed[index], uint32(kv3.Number(override["m_nDrawCallIndex"])), material)
	}

	// Aggregates draw chosen draw calls of one merged model.
	for _, item := range kv3.List(data["m_aggregateSceneObjects"]) {
		aggregate, _ := item.(map[string]any)
		if name, _ := aggregate["m_renderableModel"].(string); name != "" {
			b.aggregate(name, aggregate, lightmapped(data, aggregate["m_anyFlags"]))
		}
	}
}

// override draws one of a placement's draw calls in another material.
func (b *worldBuilder) override(placement *Placement, call uint32, material string) {
	if placement.Materials == nil {
		placement.Materials = map[uint32]string{}
	}
	placement.Materials[call] = material
	if _, ok := b.out.Materials[material]; !ok {
		b.out.Materials[material] = b.assets.material(material)
	}
}

// aggregate adds one aggregate scene object: each of its meshes that draws
// at the finest level of detail, taking the fragment transforms in order by
// the meshes that have one.
func (b *worldBuilder) aggregate(name string, aggregate map[string]any, lightmapped bool) {
	// Place each mesh.
	placement := &Placement{Model: b.model(name), Lightmapped: lightmapped}
	transforms := kv3.List(aggregate["m_fragmentTransforms"])
	next := 0
	for _, item := range kv3.List(aggregate["m_aggregateMeshes"]) {
		// Take the mesh's draw call, color and place.
		m, _ := item.(map[string]any)
		fragment := &Fragment{
			DrawCall: uint32(kv3.Number(m["m_nDrawCallIndex"])),
			Tint:     floats(m["m_vTintColor"], 255),
		}
		if m["m_bHasTransform"] == true && next < len(transforms) {
			fragment.Transform = floats(transforms[next], 1)
			next++
		}

		// A zero mask draws at every level of detail.
		if lods := uint64(kv3.Number(m["m_nLODGroupMask"])); lods == 0 || lods&1 != 0 {
			placement.Fragments = append(placement.Fragments, fragment)
		}
	}

	// Leave out an object that draws nothing.
	if len(placement.Fragments) != 0 {
		b.out.Placements = append(b.out.Placements, placement)
	}
}

// breakables is the game's table of subclasses, which gives the model of a
// prop that an entity names only by its subclass.
const breakables = "scripts/misc.vdata_c"

// prop places the model an entity spawns, in the skin and color it names. An
// entity without a model, or one the game hides, adds nothing.
func (b *worldBuilder) prop(class string, values entity.Values) {
	// Find the model on the entity, or on the subclass it names.
	name := values.Text("model")
	scale := 1.0
	if name == "" {
		name, scale = b.subclassModel(class, values.Text("subclass_name"))
	}
	if name == "" || values["rendermode"] == "kRenderNone" || values.Number("renderamt", 255) == 0 {
		return
	}

	// Place it, in its color.
	placement := &Placement{
		Model:     b.model(name),
		Transform: values.Transform(scale),
		Tint:      values.Color("rendercolor"),
		Entity:    class,
	}
	b.out.Placements = append(b.out.Placements, placement)

	// Swap the materials of the skin it wears.
	for call, material := range b.assets.skin(name+"_c", values.Text("skin")) {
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
		b.subclasses = map[string]any{}
		if table, err := b.assets.readData(breakables); err == nil {
			b.subclasses = table
		}
	}

	// A compiled table repeats what each entry inherits.
	entry, _ := b.subclasses[subclass].(map[string]any)
	name, _ := entry["m_hModel"].(string)
	return name, entity.Values(entry).Number("m_flModelScale", 1)
}

// lighting names a world's lightmaps, or returns nil for a world built without
// them.
func lighting(data map[string]any) *Lighting {
	// Name the lightmaps by their role.
	info, _ := data["m_worldLightingInfo"].(map[string]any)
	if info == nil || info["m_bHasLightmaps"] != true {
		return nil
	}
	out := &Lighting{UvScale: entity.Values(info).Vector("m_vLightmapUvScale")}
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

// rows flattens a decoded 3x4 matrix of rows into twelve floats, or returns
// nil for the identity or a malformed matrix.
func rows(value any) []float32 {
	// Flatten the rows.
	var out []float32
	for _, row := range kv3.List(value) {
		out = append(out, floats(row, 1)...)
	}

	// The identity moves nothing.
	identity := []float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0}
	if len(out) != 12 || slices.Equal(out, identity) {
		return nil
	}
	return out
}

// floats returns a decoded list of numbers divided by scale, or nil for an
// empty list or one of nothing but scale, which tints white.
func floats(value any, scale float64) []float32 {
	// Watch for a number that is not white while dividing.
	items := kv3.List(value)
	out := make([]float32, len(items))
	white := true
	for i, item := range items {
		out[i] = float32(kv3.Number(item) / scale)
		white = white && out[i] == 1
	}
	if white {
		return nil
	}
	return out
}
