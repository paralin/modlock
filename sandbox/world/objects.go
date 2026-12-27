package world

// Objects are the models, particles, text and fog a mod places. Each is an
// entity, and its handle is the object's number. The calls that move, hide and
// remove an object do what the entity calls do, on an object alone.

import (
	"cmp"
	"math"

	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm/entities"
	objectspb "github.com/paralin/modlock/src/wasm/objects"
	"github.com/pkg/errors"
)

// solidVPhysics is the solid keyvalue of a model that collides as its physics
// shape, SOLID_VPHYSICS.
const solidVPhysics float64 = 6

// errNonfinite is how the host refuses to place an entity at a position or
// facing it cannot hold.
var errNonfinite = errors.New("entity placement is nonfinite")

// errNonfiniteMove is how the host refuses to move an entity by NaN or infinity.
var errNonfiniteMove = errors.New("a move needs finite numbers")

// createModel places a model.
func (m *modWorld) createModel(request *objectspb.ModelOptions) (hostcall.Message, error) {
	// Refuse a resource or a scale the host would.
	resource := m.expand(request.GetResource())
	if err := checkModel(resource); err != nil {
		return nil, err
	}
	scale := cmp.Or(float64(request.GetScale()), 1)
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale <= 0 {
		return nil, errors.New("model scale must be finite and positive")
	}

	// Place it.
	var solid float64
	if request.GetSolid() {
		solid = solidVPhysics
	}
	return m.createObject(placedEffect, "prop_dynamic_override", request.GetPosition(), request.GetFacing(), map[string]any{
		"model":  resource,
		"solid":  solid,
		"scales": []any{scale, scale, scale},
	})
}

// createParticle places a particle system.
func (m *modWorld) createParticle(request *objectspb.ParticleOptions) (hostcall.Message, error) {
	resource := m.expand(request.GetResource())
	if err := checkParticle(resource); err != nil {
		return nil, err
	}
	return m.createObject(placedEffect, "info_particle_system", request.GetPosition(), request.GetFacing(), map[string]any{
		"effect": resource,
	})
}

// createText places a text.
func (m *modWorld) createText(request *objectspb.TextOptions) (hostcall.Message, error) {
	return m.createObject(placedText, "point_worldtext", request.GetPosition(), request.GetFacing(), map[string]any{
		"message_text": request.GetText(),
	})
}

// createFog places a fog volume. The sandbox keeps the box's origin and does
// not shade it.
func (m *modWorld) createFog(request *objectspb.FogOptions) (hostcall.Message, error) {
	return m.createObject(placedEffect, "env_volumetric_fog_volume", request.GetPosition(), request.GetFacing(), map[string]any{
		"FogStrength": float64(request.GetStrength()),
	})
}

// createObject places an entity of class with keys as the mod's object and
// answers with its number.
func (m *modWorld) createObject(kind placedKind, class string, position *geometry.Vec3, facing *geometry.EulerAngles, keys map[string]any) (hostcall.Message, error) {
	if !finitePlacement(position, facing) {
		return nil, errNonfinite
	}
	keys["classname"] = class
	handle := m.place(kind, &entity{
		class:    class,
		position: hostcall.Vec3(position),
		facing:   hostcall.Angles(facing),
		keys:     keys,
	})
	return &objectspb.ObjectResponse{Object: handle}, nil
}

// object returns how the mod placed the object with handle, or refuses one
// that is not its object, such as an entity from CreateEntity.
func (m *modWorld) object(handle uint32) (placedKind, error) {
	kind := m.placed[handle]
	if kind == placedEntity {
		return 0, errors.New("no object has that identifier")
	}
	return kind, nil
}

// moveObject places an object while its entity is live. An omitted facing
// leaves the current one, but turns a text to zero angles, as the host does.
func (m *modWorld) moveObject(request *objectspb.MoveObjectRequest) (hostcall.Message, error) {
	// Find the object.
	kind, err := m.object(request.GetObject())
	if err != nil {
		return nil, err
	}

	// Move its entity.
	if !finitePlacement(request.GetPosition(), request.GetFacing()) {
		return nil, errNonfiniteMove
	}
	facing := request.GetFacing()
	if facing == nil && kind == placedText {
		facing = &geometry.EulerAngles{}
	}
	if moved := m.index.entity(request.GetObject()); moved != nil {
		moved.move(hostcall.Vec3(request.GetPosition()), facing)
	}
	return nil, nil
}

// setText replaces a text's words. The host builds a text that is gone again;
// the sandbox leaves it gone.
func (m *modWorld) setText(request *objectspb.SetTextRequest) (hostcall.Message, error) {
	// Find the text.
	kind, err := m.object(request.GetObject())
	if err != nil {
		return nil, err
	}
	if kind != placedText {
		return nil, errors.New("the object is not text")
	}

	// Replace its words.
	if text := m.index.entity(request.GetObject()); text != nil {
		text.set("message_text", request.GetText())
	}
	return nil, nil
}

// limitObject answers a call that hides an object from players or shows it to
// them, as limit does for any entity.
func (m *modWorld) limitObject(handle uint32, players []int32) (hostcall.Message, error) {
	if _, err := m.object(handle); err != nil {
		return nil, err
	}
	return m.limit(handle, players)
}

// removeObject takes out an object, live or not.
func (m *modWorld) removeObject(request *objectspb.ObjectRequest) (hostcall.Message, error) {
	if _, err := m.object(request.GetObject()); err != nil {
		return nil, err
	}
	if _, err := m.remove(request.GetObject()); err != nil {
		return nil, err
	}
	return nil, nil
}

// objectEntity answers with the live entity of a model, particle or fog volume.
func (m *modWorld) objectEntity(request *objectspb.ObjectRequest) (hostcall.Message, error) {
	// Refuse a text, whose entity the host does not name.
	kind, err := m.object(request.GetObject())
	if err != nil {
		return nil, err
	}
	if kind == placedText {
		return nil, errors.New("the object is text, which has no entity")
	}

	// Its number is its entity's handle while the entity lives.
	if m.index.entity(request.GetObject()) == nil {
		return nil, errors.New("the object is no longer live")
	}
	return &entities.EntityResponse{Entity: request.GetObject()}, nil
}
