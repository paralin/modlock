package sandbox

import (
	"math"
	"regexp"
	"strings"

	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm/entities"
	objectspb "github.com/paralin/modlock/src/wasm/objects"
	"github.com/pkg/errors"
)

// worldObject is a model, particle, text or fog volume a mod placed. The host
// numbers each mod's objects from 1, apart from entity handles. The sandbox
// draws none of them, so it keeps only the entity behind each.
type worldObject struct {
	// text marks floating text, the one kind the host gives no entity.
	text bool
	// entity is the handle of the entity behind the object, or 0 for text and
	// once that entity is gone.
	entity uint32
}

// createModel places a prop_dynamic_override and returns its object id. The
// resource and scale checks are the host's, as in
// src/render/world_effect_game_factory.cc.
func (s *Sandbox) createModel(from *caller, request *objectspb.ModelOptions) (message, error) {
	// Check the resource and the scale.
	resource := withAddon(request.GetResource(), contentAddon(from.build))
	if !strings.HasPrefix(resource, "models/") || !strings.HasSuffix(resource, ".vmdl") || strings.Contains(resource, "..") {
		return nil, errors.New("model resource must be a game-relative models/*.vmdl path")
	}
	scale := float64(request.GetScale())
	if scale == 0 {
		scale = 1
	}
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale < 0 {
		return nil, errors.New("model scale must be finite and positive")
	}

	// Place it, solid as the game's VPhysics models are.
	solid := float64(0)
	if request.GetSolid() {
		solid = 6
	}
	return s.placeObject(from, "prop_dynamic_override", map[string]any{
		"model":  resource,
		"solid":  solid,
		"scales": []any{scale, scale, scale},
	}, request.GetPosition(), request.GetFacing())
}

// particlePath matches the particle resources the host accepts.
var particlePath = regexp.MustCompile(`^particles/[a-zA-Z0-9/_.-]*\.vpcf$`)

// createParticle places an info_particle_system.
func (s *Sandbox) createParticle(from *caller, request *objectspb.ParticleOptions) (message, error) {
	resource := withAddon(request.GetResource(), contentAddon(from.build))
	if !particlePath.MatchString(resource) || strings.Contains(resource, "..") {
		return nil, errors.New("particle resource must be a game-relative particles/*.vpcf path")
	}
	return s.placeObject(from, "info_particle_system", map[string]any{"effect": resource}, request.GetPosition(), request.GetFacing())
}

// createFog places an env_volumetric_fog_volume.
func (s *Sandbox) createFog(from *caller, request *objectspb.FogOptions) (message, error) {
	keys := map[string]any{"FogStrength": float64(request.GetStrength())}
	return s.placeObject(from, "env_volumetric_fog_volume", keys, request.GetPosition(), request.GetFacing())
}

// createText places floating text.
func (s *Sandbox) createText(from *caller, request *objectspb.TextOptions) (message, error) {
	if err := checkPlacement(request.GetPosition(), request.GetFacing()); err != nil {
		return nil, err
	}
	return &objectspb.ObjectResponse{Object: s.worldOf(from).keep(&worldObject{text: true})}, nil
}

// placeObject indexes an entity of class with keys at position and facing,
// and answers with the id of the object it backs.
func (s *Sandbox) placeObject(from *caller, class string, keys map[string]any, position *geometry.Vec3, facing *geometry.EulerAngles) (message, error) {
	// Check the place before the entity exists.
	if err := checkPlacement(position, facing); err != nil {
		return nil, err
	}

	// Index the entity, then number the object.
	keys["classname"] = class
	object := &worldObject{}
	entity := &mapEntity{class: class, keys: keys, object: object, position: copyVec3(position), facing: copyAngles(facing)}
	entity.placeKeys()
	object.entity = s.entities.add(entity)
	return &objectspb.ObjectResponse{Object: s.worldOf(from).keep(object)}, nil
}

// objectOf returns the calling mod's object with id, or the host's error.
func (s *Sandbox) objectOf(from *caller, id uint32) (*worldObject, error) {
	if object := s.worldOf(from).objects[id]; object != nil {
		return object, nil
	}
	return nil, errors.New("no object has that identifier")
}

// moveObject places an object, moving the entity behind it while that is
// live. An omitted facing leaves the current one.
func (s *Sandbox) moveObject(from *caller, request *objectspb.MoveObjectRequest) error {
	// Move the entity, whose keyvalues name its place.
	object, err := s.objectOf(from, request.GetObject())
	if err != nil {
		return err
	}
	if entity := s.entities.entity(object.entity); entity != nil {
		entity.position = copyVec3(request.GetPosition())
		if request.Facing != nil {
			entity.facing = copyAngles(request.GetFacing())
		}
		entity.placeKeys()
	}
	return nil
}

// setText accepts new words for a text object.
func (s *Sandbox) setText(from *caller, request *objectspb.SetTextRequest) error {
	object, err := s.objectOf(from, request.GetObject())
	if err == nil && !object.text {
		return errors.New("the object is not text")
	}
	return err
}

// removeObject takes the object, and the entity behind it, out of the world.
func (s *Sandbox) removeObject(from *caller, request *objectspb.ObjectRequest) error {
	// Forget the object, then the entity.
	object, err := s.objectOf(from, request.GetObject())
	if err != nil {
		return err
	}
	delete(s.worldOf(from).objects, request.GetObject())
	s.forgetEntity(object.entity)
	return nil
}

// objectEntity returns the live entity of a model, particle or fog volume.
func (s *Sandbox) objectEntity(from *caller, request *objectspb.ObjectRequest) (message, error) {
	object, err := s.objectOf(from, request.GetObject())
	switch {
	case err != nil:
		return nil, err
	case object.text:
		return nil, errors.New("the object is text, which has no entity")
	case object.entity == 0:
		return nil, errors.New("the object is no longer live")
	}
	return &entities.EntityResponse{Entity: object.entity}, nil
}
