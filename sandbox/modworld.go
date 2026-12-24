package sandbox

import (
	"maps"
	"slices"
)

// modWorld is what one mod placed in the session's world. The host keeps one
// world per mod: a mod removes only the entities it created, numbers its own
// world objects from 1, and loses all of them when it unloads. A reload takes
// the running instance's world out before the new build starts, and a build
// that fails to start gets the old world back with the old instance.
type modWorld struct {
	// created holds the handles the mod's CreateEntity allocated. Kill leaves
	// a handle here, so a later RemoveEntity reports the entity already gone
	// instead of refusing it.
	created map[uint32]struct{}
	// objects holds the mod's world objects by the ids its Create calls
	// returned.
	objects map[uint32]*worldObject
	// last is the id of the last object placed.
	last uint32
}

// keep holds object under the mod's next id, which it returns.
func (w *modWorld) keep(object *worldObject) uint32 {
	w.last++
	w.objects[w.last] = object
	return w.last
}

// takenWorld is a mod's world taken out of the session, with the entities
// it held, so that a failed reload can put it back.
type takenWorld struct {
	// world is the mod's world.
	world *modWorld
	// entities holds its live entities by handle.
	entities map[uint32]*mapEntity
}

// worldOf returns the calling mod's world, creating an empty one on first
// use.
func (s *Sandbox) worldOf(from *caller) *modWorld {
	world := s.worlds[from.slug()]
	if world == nil {
		world = &modWorld{created: map[uint32]struct{}{}, objects: map[uint32]*worldObject{}}
		s.worlds[from.slug()] = world
	}
	return world
}

// takeWorld takes mod's world out of the session, as the host clears it when
// the mod unloads: its entities, including those behind its world objects,
// leave the index. It returns nil when the mod placed nothing.
func (s *Sandbox) takeWorld(mod string) *takenWorld {
	// Take the world from the session.
	world := s.worlds[mod]
	if world == nil {
		return nil
	}
	delete(s.worlds, mod)

	// Drop the entities it still holds.
	handles := slices.Collect(maps.Keys(world.created))
	for _, object := range world.objects {
		handles = append(handles, object.entity)
	}
	taken := &takenWorld{world: world, entities: map[uint32]*mapEntity{}}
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
	s.worlds[mod] = taken.world
	for _, handle := range slices.Sorted(maps.Keys(taken.entities)) {
		s.entities.put(handle, taken.entities[handle])
	}
}
