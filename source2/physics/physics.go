// Package physics reads the collision shapes of a Source 2 model's PHYS
// block, a map's world_physics model included, as triangles in model space
// with the collision attribute that says what each shape blocks.
//
// A model's physics is a list of parts, each with spheres, capsules, convex
// hulls and triangle meshes. A compiled map packs most of its world into
// compound shapes, each a bundle of hulls, meshes and capsules under one
// attribute. Shapes streams them all, one shape at a time, so a map's tens of
// thousands of hulls never sit in memory at once.
package physics

import (
	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/resource"
	"github.com/pkg/errors"
)

// Physics is a decoded PHYS block.
type Physics struct {
	// data is the block's root object.
	data map[string]any
}

// Read decodes the PHYS block of a compiled model's blocks.
func Read(blocks []resource.Block) (*Physics, error) {
	for _, block := range blocks {
		if block.Tag != "PHYS" {
			continue
		}
		value, err := kv3.Decode(block.Data)
		if err != nil {
			return nil, errors.Wrap(err, "PHYS")
		}
		data, _ := value.(map[string]any)
		return &Physics{data: data}, nil
	}
	return nil, errors.New("no PHYS block")
}

// kinds are the kinds of shape a part or a compound holds, in the order Shapes
// passes them.
var kinds = []struct {
	// list names a part's shapes of the kind, and inner the field each wraps
	// its geometry in.
	list, inner string
	// compound names a compound's shapes of the kind, which hold their
	// geometry directly.
	compound string
	// build turns the geometry into triangles.
	build func(attr int, pose []float64, geometry map[string]any) *Shape
}{
	{"m_spheres", "m_Sphere", "m_Spheres", sphere},
	{"m_capsules", "m_Capsule", "m_Capsules", capsule},
	{"m_hulls", "m_Hull", "m_Hulls", hull},
	{"m_meshes", "m_Mesh", "m_Meshes", mesh},
}

// Shapes calls fn with each shape of every part, compounds included, and
// returns how many it passed. A shape it cannot read is left out. fn may
// keep the shape; Shapes builds a new one for each call.
func (p *Physics) Shapes(fn func(Shape)) int {
	// Pass on each shape that has triangles.
	count := 0
	emit := func(s *Shape) {
		if len(s.Triangles) != 0 {
			fn(*s)
			count++
		}
	}
	for index, part := range kv3.List(p.data["m_parts"]) {
		// The part's own shapes each have an attribute.
		shape := field(part, "m_rnShape")
		pose := p.pose(index)
		for _, kind := range kinds {
			for _, item := range kv3.List(shape[kind.list]) {
				emit(kind.build(attribute(item), pose, field(item, kind.inner)))
			}
		}

		// Each compound's shapes share the compound's.
		for _, item := range kv3.List(shape["m_compounds"]) {
			attr, compound := attribute(item), field(item, "m_Compound")
			for _, kind := range kinds {
				for _, item := range kv3.List(compound[kind.compound]) {
					geometry, _ := item.(map[string]any)
					emit(kind.build(attr, pose, geometry))
				}
			}
		}
	}
	return count
}

// pose returns the bind pose of the part at index, or nil when it has no
// whole one.
func (p *Physics) pose(index int) []float64 {
	// A part past the list has none.
	poses := kv3.List(p.data["m_bindPose"])
	if index >= len(poses) {
		return nil
	}

	// A pose is a matrix of three rows of four.
	pose := numbers(poses[index])
	if len(pose) != 12 {
		return nil
	}
	return pose
}

// field returns an object's field as an object, or nil.
func field(value any, key string) map[string]any {
	object, _ := value.(map[string]any)
	inner, _ := object[key].(map[string]any)
	return inner
}
