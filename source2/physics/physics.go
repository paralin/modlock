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
	// Find the block, then decode it.
	block, ok := resource.Find(blocks, "PHYS")
	if !ok {
		return nil, errors.New("no PHYS block")
	}
	value, err := kv3.Decode(block)
	if err != nil {
		return nil, errors.Wrap(err, "PHYS")
	}
	data, _ := value.(map[string]any)
	return &Physics{data: data}, nil
}

// Attributes returns the collision attributes shapes refer to.
func (p *Physics) Attributes() []Attribute {
	var out []Attribute
	for _, item := range kv3.List(p.data["m_collisionAttributes"]) {
		out = append(out, readAttribute(item))
	}
	return out
}

// geometry is a kind of shape a part stores.
type geometry struct {
	// list names a part's shapes of the kind.
	list string
	// field names the geometry inside one of them.
	field string
	// compound names a compound's geometries of the kind, which it holds
	// directly.
	compound string
	// build adds a stored geometry's points and triangles to a shape.
	build func(b *builder, stored map[string]any)
}

// geometries are the kinds of shape a part stores, in the order Shapes passes
// them.
var geometries = [4]geometry{
	{"m_spheres", "m_Sphere", "m_Spheres", (*builder).sphere},
	{"m_capsules", "m_Capsule", "m_Capsules", (*builder).capsule},
	{"m_hulls", "m_Hull", "m_Hulls", (*builder).hull},
	{"m_meshes", "m_Mesh", "m_Meshes", (*builder).mesh},
}

// Shapes calls fn with each shape of every part, compounds included, and
// returns how many it passed. A shape it cannot read is left out. fn may
// keep the shape; Shapes builds a new one for each call.
func (p *Physics) Shapes(fn func(Shape)) int {
	// Place each part by its own bind pose, a 3 by 4 matrix, if it has one.
	poses := kv3.List(p.data["m_bindPose"])
	count := 0
	for i, part := range kv3.List(p.data["m_parts"]) {
		var pose []float64
		if i < len(poses) {
			if pose = numbers(poses[i]); len(pose) != 12 {
				pose = nil
			}
		}
		emit := func(attribute int, kind geometry, stored map[string]any) {
			b := &builder{shape: Shape{Attribute: attribute}, pose: pose}
			if kind.build(b, stored); len(b.shape.Triangles) != 0 {
				fn(b.shape)
				count++
			}
		}

		// Pass the part's own shapes, each wrapping its geometry in a field.
		shape := field(part, "m_rnShape")
		for _, kind := range geometries {
			for _, item := range kv3.List(shape[kind.list]) {
				emit(attributeOf(item), kind, field(item, kind.field))
			}
		}

		// Pass each compound's shapes, which share its attribute.
		for _, item := range kv3.List(shape["m_compounds"]) {
			compound := field(item, "m_Compound")
			for _, kind := range geometries {
				for _, stored := range kv3.List(compound[kind.compound]) {
					stored, _ := stored.(map[string]any)
					emit(attributeOf(item), kind, stored)
				}
			}
		}
	}
	return count
}

// attributeOf returns a stored shape's collision attribute index, or -1.
func attributeOf(item any) int {
	stored, _ := item.(map[string]any)
	if value, ok := stored["m_nCollisionAttributeIndex"]; ok {
		return int(kv3.Number(value))
	}
	return -1
}

// field returns an object's field as an object, or nil.
func field(value any, key string) map[string]any {
	object, _ := value.(map[string]any)
	inner, _ := object[key].(map[string]any)
	return inner
}

// numbers returns a decoded KeyValues3 list of numbers.
func numbers(value any) []float64 {
	items := kv3.List(value)
	out := make([]float64, len(items))
	for i, item := range items {
		out[i] = kv3.Number(item)
	}
	return out
}
