package sandbox

// World objects are the models, particles, text and fog a mod places. Each is
// an entity, and its handle is the object's number. The calls that move, hide
// and remove an object do what the entity calls do, on an object alone. The
// sandbox does not draw any of them.

import (
	"math"
	"strings"

	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/entities"
	objectspb "github.com/paralin/modlock/src/wasm/objects"
)

// placedKind is which call placed an entity a mod made.
type placedKind int

const (
	// placedEntity is an entity from CreateEntity, SpawnNpc or CreatePickup.
	placedEntity placedKind = iota
	placedText
	// placedEffect is a model, a particle or a fog box.
	placedEffect
)

// answerObjectCall handles the calls that create an object, SetText and
// ObjectEntity, and the deprecated calls that move, hide, show and remove one.
func (s *Sandbox) answerObjectCall(build *Build, call *wasm.Call) *wasm.Reply {
	method := call.GetMethod()
	switch method {
	case "CreateModel":
		request := &objectspb.ModelOptions{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.createModel(build, request)
	case "CreateText":
		request := &objectspb.TextOptions{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.createText(build, request)
	case "CreateParticle":
		request := &objectspb.ParticleOptions{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.createParticle(build, request)
	case "CreateFog":
		request := &objectspb.FogOptions{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.createFog(build, request)
	case "MoveObject":
		request := &objectspb.MoveObjectRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.moveObject(build, request)
	case "SetText":
		request := &objectspb.SetTextRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.setText(build, request)
	case "SetObjectHidden":
		request := &objectspb.SetObjectHiddenRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.limitObject(build, request.GetObject(), nil)
	case "ShowObjectOnlyTo":
		request := &objectspb.ShowObjectOnlyToRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.limitObject(build, request.GetObject(), request.GetPlayers())
	case "ShowObjectToAll", "RemoveObject", "ObjectEntity":
		request := &objectspb.ObjectRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		switch method {
		case "ShowObjectToAll":
			return s.limitObject(build, request.GetObject(), nil)
		case "RemoveObject":
			return s.removeObject(build, request)
		default:
			return s.objectEntity(build, request)
		}
	default:
		return nil
	}
}

// createModel places a prop_dynamic_override and returns its handle. The
// resource and scale checks are the host's.
func (s *Sandbox) createModel(build *Build, request *objectspb.ModelOptions) *wasm.Reply {
	resource := withAddon(request.GetResource(), contentAddon(build))
	if reason := modelResource(resource); reason != "" {
		return &wasm.Reply{Error: reason}
	}
	scale := float64(request.GetScale())
	if scale == 0 {
		scale = 1
	}
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale <= 0 {
		return &wasm.Reply{Error: "model scale must be finite and positive"}
	}
	if !finitePlacement(request.GetPosition(), request.GetFacing()) {
		return &wasm.Reply{Error: "entity placement is nonfinite"}
	}
	solid := float64(0)
	if request.GetSolid() {
		solid = 6
	}
	entity := &mapEntity{
		class: "prop_dynamic_override",
		keys: map[string]any{
			"classname": "prop_dynamic_override",
			"model":     resource,
			"solid":     solid,
			"scales":    []any{scale, scale, scale},
		},
	}
	return s.keepObject(build, placedEffect, entity, request.GetPosition(), request.GetFacing())
}

// createParticle places an info_particle_system. The resource check is the
// host's.
func (s *Sandbox) createParticle(build *Build, request *objectspb.ParticleOptions) *wasm.Reply {
	resource := withAddon(request.GetResource(), contentAddon(build))
	if reason := particleResource(resource); reason != "" {
		return &wasm.Reply{Error: reason}
	}
	if !finitePlacement(request.GetPosition(), request.GetFacing()) {
		return &wasm.Reply{Error: "entity placement is nonfinite"}
	}
	entity := &mapEntity{
		class: "info_particle_system",
		keys: map[string]any{
			"classname": "info_particle_system",
			"effect":    resource,
		},
	}
	return s.keepObject(build, placedEffect, entity, request.GetPosition(), request.GetFacing())
}

// createText places a point_worldtext.
func (s *Sandbox) createText(build *Build, request *objectspb.TextOptions) *wasm.Reply {
	if !finitePlacement(request.GetPosition(), request.GetFacing()) {
		return &wasm.Reply{Error: "entity placement is nonfinite"}
	}
	entity := &mapEntity{
		class: "point_worldtext",
		keys: map[string]any{
			"classname":    "point_worldtext",
			"message_text": request.GetText(),
		},
	}
	return s.keepObject(build, placedText, entity, request.GetPosition(), request.GetFacing())
}

// createFog places an env_volumetric_fog_volume. The sandbox keeps the box's
// origin and does not shade it.
func (s *Sandbox) createFog(build *Build, request *objectspb.FogOptions) *wasm.Reply {
	if !finitePlacement(request.GetPosition(), request.GetFacing()) {
		return &wasm.Reply{Error: "entity placement is nonfinite"}
	}
	entity := &mapEntity{
		class: "env_volumetric_fog_volume",
		keys: map[string]any{
			"classname":   "env_volumetric_fog_volume",
			"FogStrength": float64(request.GetStrength()),
		},
	}
	return s.keepObject(build, placedEffect, entity, request.GetPosition(), request.GetFacing())
}

// keepObject places entity as the mod's object and returns its handle.
func (s *Sandbox) keepObject(build *Build, kind placedKind, entity *mapEntity, position *geometry.Vec3, facing *geometry.EulerAngles) *wasm.Reply {
	entity.position = copyVec3(position)
	entity.facing = copyAngles(facing)
	handle := s.placeEntity(build, kind, entity)
	data, _ := (&objectspb.ObjectResponse{Object: handle}).MarshalVT()
	return &wasm.Reply{Response: data}
}

// refuseObject returns why handle is not one of the mod's objects, or nil. A
// handle the mod did not make reads as a placedEntity, which is no object.
func (s *Sandbox) refuseObject(build *Build, handle uint32) *wasm.Reply {
	if s.worldOf(build).placed[handle] == placedEntity {
		return &wasm.Reply{Error: "no object has that identifier"}
	}
	return nil
}

// moveObject places an object while its entity is live. An omitted facing
// leaves the current one, but turns a text to zero angles, as the host does.
func (s *Sandbox) moveObject(build *Build, request *objectspb.MoveObjectRequest) *wasm.Reply {
	handle := request.GetObject()
	if refused := s.refuseObject(build, handle); refused != nil {
		return refused
	}
	facing := request.Facing
	if facing == nil && s.worldOf(build).placed[handle] == placedText {
		facing = &geometry.EulerAngles{}
	}
	if entity := s.entities.entity(handle); entity != nil {
		position := request.GetPosition()
		if position == nil {
			position = &geometry.Vec3{}
		}
		entity.move(position, facing)
	}
	return &wasm.Reply{}
}

// setText replaces a text object's words. The host builds a text that is gone
// again; the sandbox leaves it gone.
func (s *Sandbox) setText(build *Build, request *objectspb.SetTextRequest) *wasm.Reply {
	handle := request.GetObject()
	if refused := s.refuseObject(build, handle); refused != nil {
		return refused
	}
	if s.worldOf(build).placed[handle] != placedText {
		return &wasm.Reply{Error: "the object is not text"}
	}
	if entity := s.entities.entity(handle); entity != nil {
		entity.keys["message_text"] = request.GetText()
	}
	return &wasm.Reply{}
}

// limitObject answers a call that hides or shows an object, as limitEntity
// does for any entity.
func (s *Sandbox) limitObject(build *Build, handle uint32, players []int32) *wasm.Reply {
	if refused := s.refuseObject(build, handle); refused != nil {
		return refused
	}
	return s.limitEntity(build, handle, players)
}

// removeObject takes an object out of the world.
func (s *Sandbox) removeObject(build *Build, request *objectspb.ObjectRequest) *wasm.Reply {
	if refused := s.refuseObject(build, request.GetObject()); refused != nil {
		return refused
	}
	s.removePlaced(build, request.GetObject())
	return &wasm.Reply{}
}

// objectEntity returns the live entity of a model, particle or fog volume.
func (s *Sandbox) objectEntity(build *Build, request *objectspb.ObjectRequest) *wasm.Reply {
	handle := request.GetObject()
	if refused := s.refuseObject(build, handle); refused != nil {
		return refused
	}
	if s.worldOf(build).placed[handle] == placedText {
		return &wasm.Reply{Error: "the object is text, which has no entity"}
	}
	if s.entities.entity(handle) == nil {
		return &wasm.Reply{Error: "the object is no longer live"}
	}
	data, _ := (&entities.EntityResponse{Entity: handle}).MarshalVT()
	return &wasm.Reply{Response: data}
}

// modelResource returns why the host would refuse resource as a model, or
// empty when it accepts it, as src/render/world_effect_game_factory.cc
// checks it.
func modelResource(resource string) string {
	if !strings.HasPrefix(resource, "models/") || !strings.HasSuffix(resource, ".vmdl") || strings.Contains(resource, "..") {
		return "model resource must be a game-relative models/*.vmdl path"
	}
	return ""
}

// particleResource returns why the host would refuse resource as a
// particle, or empty when it accepts it.
func particleResource(resource string) string {
	if !strings.HasPrefix(resource, "particles/") || !strings.HasSuffix(resource, ".vpcf") || strings.Contains(resource, "..") || !particleChars(resource) {
		return "particle resource must be a game-relative particles/*.vpcf path"
	}
	return ""
}

// particleChars reports whether resource holds only the characters the host
// accepts in a particle path.
func particleChars(resource string) bool {
	for i := 0; i < len(resource); i++ {
		c := resource[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '/' || c == '_' || c == '-' || c == '.':
		default:
			return false
		}
	}
	return true
}
