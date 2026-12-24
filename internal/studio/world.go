package studio

import (
	"net/http"
	"slices"
	"strings"

	"github.com/paralin/modlock/source2/kv3"
)

// world answers a compiled map's World: every model its world nodes place,
// read from the map's world.vwrld_c and each node it names, and what its
// entities add.
func (a *Assets) world(w http.ResponseWriter, r *http.Request) error {
	// Read the world's list of nodes.
	data, _, err := a.readData(r.PathValue("name"))
	if err != nil {
		return err
	}

	// Place each node's scene objects and aggregates; a node that cannot be
	// read is left out.
	b := worldBuilder{assets: a, out: &World{Materials: map[string]*Material{}, Lighting: lighting(data)}, models: map[string]uint32{}}
	for _, node := range data.objects("m_worldNodes") {
		prefix := node.text("m_worldNodePrefix")
		if prefix == "" {
			continue
		}
		if node, _, err := a.readData(strings.ReplaceAll(prefix, "\\", "/") + ".vwnod_c"); err == nil {
			b.node(node)
		}
	}

	// Add what the entities do.
	b.entities(data)
	return writeMessage(w, b.out)
}

// worldBuilder gathers a World from its nodes, naming each model once.
type worldBuilder struct {
	// assets reads the world's files.
	assets *Assets
	// out is the world so far.
	out *World
	// models holds each model's index in out.
	models map[string]uint32

	// subclasses is the game's table of breakable props, read on first use.
	subclasses fields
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

// override draws a placement's draw call in another material.
func (b *worldBuilder) override(placement *Placement, call uint32, material string) {
	if placement.Materials == nil {
		placement.Materials = map[uint32]string{}
	}
	placement.Materials[call] = material
	if _, ok := b.out.Materials[material]; !ok {
		b.out.Materials[material] = b.assets.material(material)
	}
}

// bakedGeometry is the object flag of a mesh the bake gave lightmap
// coordinates.
const bakedGeometry = 0x20000

// lightmapped returns whether an object's flags put it in the lightmaps. A map
// compiled before the flag existed marks no object, and its node says so.
func lightmapped(node fields, flags any) bool {
	if !node.is("m_bHasBakedGeometryFlag") {
		return true
	}
	return flags == "OBJECT_TYPE_BAKED_GEOMETRY" || uint64(kv3.Number(flags))&bakedGeometry != 0
}

// node adds one world node's placements.
func (b *worldBuilder) node(data fields) {
	// Scene objects draw a whole model at a transform.
	objects := data.objects("m_sceneObjects")
	placed := make([]*Placement, len(objects))
	for i, object := range objects {
		name := object.text("m_renderableModel")
		if name == "" {
			continue
		}
		placed[i] = &Placement{
			Model:       b.model(name),
			Transform:   rows(object["m_vTransform"]),
			Tint:        floats(object["m_vTintColor"], 1),
			Lightmapped: lightmapped(data, object["m_nObjectTypeFlags"]),
		}
		b.out.Placements = append(b.out.Placements, placed[i])
	}

	// Material overrides name a scene object's draw call.
	for _, override := range data.objects("m_materialOverrides") {
		index, material := int(override.number("m_nSceneObjectIndex")), override.text("m_pMaterial")
		if index >= 0 && index < len(placed) && placed[index] != nil && material != "" {
			b.override(placed[index], uint32(override.number("m_nDrawCallIndex")), material)
		}
	}

	// Aggregates draw chosen draw calls of one merged model.
	for _, aggregate := range data.objects("m_aggregateSceneObjects") {
		if name := aggregate.text("m_renderableModel"); name != "" {
			b.aggregate(name, aggregate, lightmapped(data, aggregate["m_anyFlags"]))
		}
	}
}

// aggregate adds one aggregate scene object: each of its meshes that draws
// at the finest level of detail, taking the fragment transforms in order by
// the meshes that have one.
func (b *worldBuilder) aggregate(name string, aggregate fields, lightmapped bool) {
	// Give each mesh its fragment, whose transform it takes even when it does
	// not draw.
	placement := &Placement{Model: b.model(name), Lightmapped: lightmapped}
	transforms := aggregate.list("m_fragmentTransforms")
	for _, m := range aggregate.objects("m_aggregateMeshes") {
		fragment := &Fragment{DrawCall: uint32(m.number("m_nDrawCallIndex")), Tint: floats(m["m_vTintColor"], 255)}
		if m.is("m_bHasTransform") && len(transforms) != 0 {
			fragment.Transform = floats(transforms[0], 1)
			transforms = transforms[1:]
		}

		// A zero mask draws at every level of detail.
		if lods := uint64(m.number("m_nLODGroupMask")); lods == 0 || lods&1 != 0 {
			placement.Fragments = append(placement.Fragments, fragment)
		}
	}
	if len(placement.Fragments) != 0 {
		b.out.Placements = append(b.out.Placements, placement)
	}
}

// rows flattens a decoded 3x4 matrix of rows into twelve floats, or returns
// nil for the identity or a malformed matrix.
func rows(value any) []float32 {
	// Join the rows.
	var out []float32
	for _, row := range kv3.List(value) {
		out = append(out, floats(row, 1)...)
	}

	// The page leaves the identity out.
	identity := []float32{1, 0, 0, 0, 0, 1, 0, 0, 0, 0, 1, 0}
	if len(out) != 12 || slices.Equal(out, identity) {
		return nil
	}
	return out
}

// floats returns a decoded list of numbers divided by scale, or nil for an
// empty list or one of nothing but scale, which tints white.
func floats(value any, scale float64) []float32 {
	// Scale each number, watching for one that is not white.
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
