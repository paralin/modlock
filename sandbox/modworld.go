package sandbox

// Each mod places its own things in the session's world. The host keeps one
// world per mod: a mod removes and hides only the entities it created, and
// loses all of them when it unloads. A reload takes the running instance's
// world out before the new build starts, and a build that fails to start gets
// the old world back with the old instance.

import (
	"maps"
	"slices"
)

// modWorld is what one mod placed in the session's world.
type modWorld struct {
	// placed holds how the mod made each entity, by the handle its create call
	// returned. Kill leaves a handle here, so a later RemoveEntity reports the
	// entity already gone instead of refusing it.
	placed map[uint32]placedKind
}

// takenWorld is a mod's world taken out of the session, with the entities
// it held, so that a failed reload can put it back.
type takenWorld struct {
	world    *modWorld
	entities map[uint32]*mapEntity
}

// worldOf returns the world of the mod build runs as, by its slug, creating
// an empty one on first use.
func (s *Sandbox) worldOf(build *Build) *modWorld {
	var slug string
	if build != nil {
		slug = build.Manifest.GetSlug()
	}
	world := s.worlds[slug]
	if world == nil {
		world = &modWorld{placed: map[uint32]placedKind{}}
		if s.worlds == nil {
			s.worlds = map[string]*modWorld{}
		}
		s.worlds[slug] = world
	}
	return world
}

// placeEntity indexes entity as one the mod build runs as made, and returns its
// handle.
func (s *Sandbox) placeEntity(build *Build, kind placedKind, entity *mapEntity) uint32 {
	entity.placeKeys()
	handle := s.liveEntities().add(entity)
	s.worldOf(build).placed[handle] = kind
	return handle
}

// takeWorld takes mod's world out of the session, as the host clears it when
// the mod unloads: its entities leave the index. It returns nil when the mod
// placed nothing.
func (s *Sandbox) takeWorld(mod string) *takenWorld {
	world := s.worlds[mod]
	if world == nil {
		return nil
	}
	delete(s.worlds, mod)
	taken := &takenWorld{world: world, entities: map[uint32]*mapEntity{}}
	for handle := range world.placed {
		if entity := s.entities.drop(handle); entity != nil {
			taken.entities[handle] = entity
		}
	}
	return taken
}

// restoreWorld puts back a world takeWorld took, in handle order, so the
// name and class lookups list its entities as they were created.
func (s *Sandbox) restoreWorld(mod string, taken *takenWorld) {
	if taken == nil {
		return
	}
	if s.worlds == nil {
		s.worlds = map[string]*modWorld{}
	}
	s.worlds[mod] = taken.world
	for _, handle := range slices.Sorted(maps.Keys(taken.entities)) {
		s.entities.put(handle, taken.entities[handle])
	}
}
