package sandbox

// World objects are the models, particles, text and fog a mod places. The
// host numbers each mod's objects from 1, apart from entity handles, and a
// model, particle or fog volume is also an entity ObjectEntity can return.
// Text has no entity. MoveObject and RemoveObject update that entity; the
// sandbox does not draw any of them.

import (
	"math"
	"strings"

	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/entities"
	objectspb "github.com/paralin/modlock/src/wasm/objects"
)

// objectKind is which Create call placed an object.
type objectKind int

const (
	objectModel objectKind = iota
	objectParticle
	objectText
	objectFog
)

// worldObject is one object a mod placed.
type worldObject struct {
	kind     objectKind
	entity   uint32
	text     string
	position *geometry.Vec3
	facing   *geometry.EulerAngles
}

// objectTable holds one mod's world objects under the ids its Create calls
// return, starting at 1.
type objectTable struct {
	next uint32
	byID map[uint32]*worldObject
}

// answerObjectCall handles CreateModel, CreateText, CreateParticle,
// CreateFog, MoveObject, SetText, RemoveObject and ObjectEntity.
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
	case "RemoveObject":
		request := &objectspb.ObjectRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.removeObject(build, request)
	case "ObjectEntity":
		request := &objectspb.ObjectRequest{}
		if request.UnmarshalVT(call.GetRequest()) != nil {
			return malformed(method)
		}
		return s.objectEntity(build, request)
	default:
		return nil
	}
}

// createModel places a prop_dynamic_override and returns its object id. The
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
	return s.keepObject(build, objectModel, entity, "", request.GetPosition(), request.GetFacing())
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
	return s.keepObject(build, objectParticle, entity, "", request.GetPosition(), request.GetFacing())
}

// createText places floating text. The host gives text no entity, so
// ObjectEntity refuses it.
func (s *Sandbox) createText(build *Build, request *objectspb.TextOptions) *wasm.Reply {
	if !finitePlacement(request.GetPosition(), request.GetFacing()) {
		return &wasm.Reply{Error: "entity placement is nonfinite"}
	}
	return s.keepObject(build, objectText, nil, request.GetText(), request.GetPosition(), request.GetFacing())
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
	return s.keepObject(build, objectFog, entity, "", request.GetPosition(), request.GetFacing())
}

// keepObject stores the object under the mod's next id, and indexes entity
// when the object has one. The ids start at 1, as the host's object ids do.
func (s *Sandbox) keepObject(build *Build, kind objectKind, entity *mapEntity, text string, position *geometry.Vec3, facing *geometry.EulerAngles) *wasm.Reply {
	table := &s.worldOf(build).objects
	id := table.next
	table.next++
	obj := &worldObject{
		kind:     kind,
		text:     text,
		position: copyVec3(position),
		facing:   copyAngles(facing),
	}
	if entity != nil {
		entity.object = obj
		entity.position = copyVec3(position)
		entity.facing = copyAngles(facing)
		entity.placeKeys()
		obj.entity = s.liveEntities().add(entity)
	}
	table.byID[id] = obj
	data, _ := (&objectspb.ObjectResponse{Object: id}).MarshalVT()
	return &wasm.Reply{Response: data}
}

// moveObject places an object, and the entity it backs when that entity is
// still live. An omitted facing leaves the current one.
func (s *Sandbox) moveObject(build *Build, request *objectspb.MoveObjectRequest) *wasm.Reply {
	obj := s.worldOf(build).objects.byID[request.GetObject()]
	if obj == nil {
		return &wasm.Reply{Error: "no object has that identifier"}
	}
	obj.position = copyVec3(request.GetPosition())
	if request.Facing != nil {
		obj.facing = copyAngles(request.GetFacing())
	}
	if entity := s.entities.entity(obj.entity); entity != nil {
		entity.position = copyVec3(obj.position)
		if request.Facing != nil {
			entity.facing = copyAngles(obj.facing)
		}
		entity.placeKeys()
	}
	return &wasm.Reply{}
}

// setText replaces a text object's words.
func (s *Sandbox) setText(build *Build, request *objectspb.SetTextRequest) *wasm.Reply {
	obj := s.worldOf(build).objects.byID[request.GetObject()]
	if obj == nil {
		return &wasm.Reply{Error: "no object has that identifier"}
	}
	if obj.kind != objectText {
		return &wasm.Reply{Error: "the object is not text"}
	}
	obj.text = request.GetText()
	return &wasm.Reply{}
}

// removeObject takes the object, and the entity it backs, out of the world.
func (s *Sandbox) removeObject(build *Build, request *objectspb.ObjectRequest) *wasm.Reply {
	objects := s.worldOf(build).objects.byID
	obj := objects[request.GetObject()]
	if obj == nil {
		return &wasm.Reply{Error: "no object has that identifier"}
	}
	handle := obj.entity
	delete(objects, request.GetObject())
	if handle != 0 {
		s.forgetEntity(handle)
	}
	return &wasm.Reply{}
}

// objectEntity returns the live entity of a model, particle or fog volume.
func (s *Sandbox) objectEntity(build *Build, request *objectspb.ObjectRequest) *wasm.Reply {
	obj := s.worldOf(build).objects.byID[request.GetObject()]
	if obj == nil {
		return &wasm.Reply{Error: "no object has that identifier"}
	}
	if obj.kind == objectText {
		return &wasm.Reply{Error: "the object is text, which has no entity"}
	}
	if s.entities.entity(obj.entity) == nil {
		return &wasm.Reply{Error: "the object is no longer live"}
	}
	data, _ := (&entities.EntityResponse{Entity: obj.entity}).MarshalVT()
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
