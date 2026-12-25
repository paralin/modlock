package world

import (
	"maps"
	"slices"
)

// Taken is one mod's part of a world after Take, which Restore can put back.
type Taken struct {
	// slug names the mod.
	slug string
	// mod is the mod's part, or nil when it had none.
	mod *modWorld
	// entities holds the mod's entities that were still live, by handle.
	entities map[uint32]*entity
}

// Take removes everything the mod slug placed, as the host clears an unloading
// mod, and returns it.
func (w *World) Take(slug string) *Taken {
	// A mod that placed nothing leaves nothing to remove.
	taken := &Taken{slug: slug, mod: w.mods[slug], entities: map[uint32]*entity{}}
	if taken.mod == nil {
		return taken
	}

	// Remove its part of the world and its entities.
	delete(w.mods, slug)
	for handle := range taken.mod.placed {
		if removed := w.index.remove(handle); removed != nil {
			taken.entities[handle] = removed
		}
	}
	return taken
}

// Restore puts back what Take removed under the same handles, in handle order,
// so a lookup lists the entities as they were created.
func (w *World) Restore(taken *Taken) {
	if taken.mod == nil {
		return
	}
	w.mods[taken.slug] = taken.mod
	for _, handle := range slices.Sorted(maps.Keys(taken.entities)) {
		w.index.restore(handle, taken.entities[handle])
	}
}
