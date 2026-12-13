package sandbox

// Each mod places its own things in the session's world. The host keeps one
// world per mod: a mod removes only the entities it created, numbers its own
// world objects from 1, and loses all of them when it unloads. A reload
// takes the running instance's world out before the new build starts, and a
// build that fails to start gets the old world back with the old instance.

import (
	"maps"
	"slices"
)

// modWorld is what one mod placed in the session's world.
type modWorld struct {
	// created holds the handles the mod's CreateEntity allocated. Kill leaves
	// a handle here, so a later RemoveEntity reports the entity already gone
	// instead of refusing it.
	created map[uint32]struct{}
	// objects holds the mod's world objects by the ids its Create calls
	// returned.
	objects objectTable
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
		world = &modWorld{
			created: map[uint32]struct{}{},
			objects: objectTable{next: 1, byID: map[uint32]*worldObject{}},
		}
		if s.worlds == nil {
			s.worlds = map[string]*modWorld{}
		}
		s.worlds[slug] = world
	}
	return world
}

// takeWorld takes mod's world out of the session, as the host clears it when
// the mod unloads: its entities, including those behind its world objects,
// leave the index. It returns nil when the mod placed nothing.
func (s *Sandbox) takeWorld(mod string) *takenWorld {
	world := s.worlds[mod]
	if world == nil {
		return nil
	}
	delete(s.worlds, mod)
	taken := &takenWorld{world: world, entities: map[uint32]*mapEntity{}}
	handles := slices.Collect(maps.Keys(world.created))
	for _, obj := range world.objects.byID {
		if obj.entity != 0 {
			handles = append(handles, obj.entity)
		}
	}
	for _, handle := range handles {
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
