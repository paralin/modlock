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

// createModel places a prop_dynamic_override and returns its handle. The
// resource and scale checks are the host's, as in
// src/render/world_effect_game_factory.cc.
func (s *Sandbox) createModel(from *caller, request *objectspb.ModelOptions) (message, error) {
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
	return s.placeObject(from, placedEffect, "prop_dynamic_override", map[string]any{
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
	return s.placeObject(from, placedEffect, "info_particle_system", map[string]any{"effect": resource}, request.GetPosition(), request.GetFacing())
}

// createFog places an env_volumetric_fog_volume.
func (s *Sandbox) createFog(from *caller, request *objectspb.FogOptions) (message, error) {
	keys := map[string]any{"FogStrength": float64(request.GetStrength())}
	return s.placeObject(from, placedEffect, "env_volumetric_fog_volume", keys, request.GetPosition(), request.GetFacing())
}

// createText places a point_worldtext.
func (s *Sandbox) createText(from *caller, request *objectspb.TextOptions) (message, error) {
	return s.placeObject(from, placedText, "point_worldtext", map[string]any{"message_text": request.GetText()}, request.GetPosition(), request.GetFacing())
}

// placeObject indexes an entity of class with keys at position and facing,
// and answers with its entity handle.
func (s *Sandbox) placeObject(from *caller, kind placedKind, class string, keys map[string]any, position *geometry.Vec3, facing *geometry.EulerAngles) (message, error) {
	if err := checkPlacement(position, facing); err != nil {
		return nil, err
	}
	keys["classname"] = class
	entity := &mapEntity{class: class, keys: keys, position: copyVec3(position), facing: copyAngles(facing)}
	handle := s.placeEntity(from, kind, entity)
	return &objectspb.ObjectResponse{Object: handle}, nil
}

// objectKind returns the placedKind of handle if it is one of the calling
// mod's objects, or the host's error.
func (s *Sandbox) objectKind(from *caller, handle uint32) (placedKind, error) {
	kind := s.worldOf(from).placed[handle]
	if kind != placedEffect && kind != placedText {
		return placedNone, errors.New("no object has that identifier")
	}
	return kind, nil
}

// moveObject places an object while its entity is live. An omitted facing
// leaves the current one, but turns a text to zero angles, as the host does.
func (s *Sandbox) moveObject(from *caller, request *objectspb.MoveObjectRequest) error {
	handle := request.GetObject()
	kind, err := s.objectKind(from, handle)
	if err != nil {
		return err
	}
	if err := checkPlacement(request.GetPosition(), request.GetFacing()); err != nil {
		return err
	}
	facing := request.Facing
	if facing == nil && kind == placedText {
		facing = &geometry.EulerAngles{}
	}
	if entity := s.entities.entity(handle); entity != nil {
		entity.move(request.GetPosition(), facing)
	}
	return nil
}

// setText replaces a text object's words.
func (s *Sandbox) setText(from *caller, request *objectspb.SetTextRequest) error {
	handle := request.GetObject()
	kind, err := s.objectKind(from, handle)
	if err != nil {
		return err
	}
	if kind != placedText {
		return errors.New("the object is not text")
	}
	if entity := s.entities.entity(handle); entity != nil {
		entity.keys["message_text"] = request.GetText()
	}
	return nil
}

// limitObject checks object ownership and slot bounds for visibility calls.
func (s *Sandbox) limitObject(from *caller, handle uint32, players []int32) error {
	if _, err := s.objectKind(from, handle); err != nil {
		return err
	}
	return s.limitEntity(from, handle, players)
}

// removeObject takes the object, and the entity behind it, out of the world.
func (s *Sandbox) removeObject(from *caller, request *objectspb.ObjectRequest) error {
	handle := request.GetObject()
	if _, err := s.objectKind(from, handle); err != nil {
		return err
	}
	delete(s.worldOf(from).placed, handle)
	s.entities.drop(handle)
	return nil
}

// objectEntity returns the live entity of a model, particle or fog volume.
func (s *Sandbox) objectEntity(from *caller, request *objectspb.ObjectRequest) (message, error) {
	handle := request.GetObject()
	kind, err := s.objectKind(from, handle)
	switch {
	case err != nil:
		return nil, err
	case kind == placedText:
		return nil, errors.New("the object is text, which has no entity")
	case s.entities.entity(handle) == nil:
		return nil, errors.New("the object is no longer live")
	}
	return &entities.EntityResponse{Entity: handle}, nil
}
