package world

import "slices"

// FirstEntity is the handle of the first entity in a world. Lower handles are
// free for what a session keeps elsewhere, such as its stand-in pawns.
const FirstEntity = 0x01000000

// index finds a world's entities by handle, targetname or designer class. A
// removed entity leaves a hole, so no handle is given out twice.
type index struct {
	// order holds the entities by handle from FirstEntity, nil once removed.
	order []*entity
	// names and classes list the live handles of each targetname and class.
	names, classes handles
}

// newIndex returns an index of no entities.
func newIndex() *index {
	return &index{names: handles{}, classes: handles{}}
}

// add indexes added under the next handle and returns the handle.
func (x *index) add(added *entity) uint32 {
	handle := FirstEntity + uint32(len(x.order))
	x.order = append(x.order, nil)
	x.restore(handle, added)
	return handle
}

// entity returns the live entity with handle, or nil when the handle was never
// given out or its entity has been removed.
func (x *index) entity(handle uint32) *entity {
	if handle < FirstEntity || handle-FirstEntity >= uint32(len(x.order)) {
		return nil
	}
	return x.order[handle-FirstEntity]
}

// named returns the handles of the live entities with a targetname, in the order
// they took it. No entity is listed under the empty name.
func (x *index) named(name string) []uint32 {
	return x.names[name]
}

// ofClass returns the handles of the live entities of a designer class, in the
// order they took it.
func (x *index) ofClass(class string) []uint32 {
	return x.classes[class]
}

// remove takes out the entity with handle and returns it, or nil when it was
// already gone.
func (x *index) remove(handle uint32) *entity {
	// Find the entity.
	removed := x.entity(handle)
	if removed == nil {
		return nil
	}

	// Leave a hole at its handle, and its name and class without it.
	x.names.move(handle, removed.name, "")
	x.classes.move(handle, removed.class, "")
	x.order[handle-FirstEntity] = nil
	return removed
}

// restore puts an entity at a handle whose place is empty.
func (x *index) restore(handle uint32, restored *entity) {
	x.order[handle-FirstEntity] = restored
	x.names.move(handle, "", restored.name)
	x.classes.move(handle, "", restored.class)
}

// write stores raw under field of the entity with handle, which moves to its
// new targetname and class when the write changes them.
func (x *index) write(handle uint32, field string, raw any) {
	// Write the field, then list the entity under what it is called now.
	written := x.entity(handle)
	name, class := written.name, written.class
	written.set(field, raw)
	x.names.move(handle, name, written.name)
	x.classes.move(handle, class, written.class)
}

// handles lists entity handles by a text they share, such as a targetname.
type handles map[string][]uint32

// move takes handle out of the list for from and adds it to the end of the
// list for to. Empty text has no list, and an unchanged text keeps its order.
func (h handles) move(handle uint32, from, to string) {
	if from == to {
		return
	}
	if from != "" {
		left := slices.DeleteFunc(h[from], func(listed uint32) bool { return listed == handle })
		if h[from] = left; len(left) == 0 {
			delete(h, from)
		}
	}
	if to != "" {
		h[to] = append(h[to], handle)
	}
}
