package main

import "slices"

// class is a kind of thing a mod addresses by a number the host gives it.
// A request whose first field is the class's field calls a method of the
// class.
type class struct {
	// name is the class's name in every language.
	name string
	doc  string
	// parent is the class this one extends, or nil. A class with a parent
	// holds the parent's number and has every method of the parent.
	parent *class
	// field is the field name that holds the class's number, or empty for a
	// class whose calls and results are listed by method instead.
	field string
	// calls are the methods that belong to the class though their first
	// field's name does not say so.
	calls []string
	// makes are the methods whose result is a value of the class though its
	// field's name does not say so.
	makes []string
	// key is the member that holds the number, in lowerCamel form, and
	// goKey and goType are its Go name and type.
	key    string
	keyDoc string
	goKey  string
	goType string
	// alias is a deprecated name of the key, in lowerCamel form, and goAlias
	// its Go name, or empty.
	alias   string
	goAlias string
	// noun is the word a method name drops, such as Object in MoveObject.
	noun string
	// also are other field names that hold the class, such as the two players
	// of a kill.
	also []string
	// interned gives each connection that holds the number its own value, so
	// == tells whether two values are the same thing and a value that comes
	// back for a new holder never finds the old one's entry in a table.
	// Languages that compare objects by identity keep one object per holder
	// and release it when the holder changes; Go's value carries a count of
	// the holders, kept by hand beside the library's player list.
	interned bool
	// scenery marks a class whose values are never a player's hero, so moving
	// or removing one leaves every Pawn the mod read in the event as it was.
	scenery bool
}

// entityClass is the class of any entity, which every kind of thing a mod
// places in the world extends. Many other calls take an entity's handle as a
// number, so its calls and results are listed by method.
var entityClass = &class{
	name:   "Entity",
	doc:    "Entity is one entity in the world, by its entity handle. Any live entity\ncan be moved and pushed; the mod hides, shows and removes only its own.",
	key:    "entity",
	goKey:  "Handle",
	goType: "uint32",
	keyDoc: "entity is the entity's handle, as traces and damage events report it.",
	noun:   "Entity",
	calls:  []string{"MoveEntity", "PushEntity", "RemoveEntity", "SetEntityHidden", "ShowEntityOnlyTo", "ShowEntityToAll"},
	makes:  []string{"CreateEntity"},
}

// classes are the classes of the mod libraries, each after its parent.
var classes = []*class{
	{
		name:     "Player",
		doc:      "Player addresses one connected player by their server slot.",
		field:    "player",
		key:      "slot",
		goKey:    "Slot",
		goType:   "int32",
		keyDoc:   "slot identifies the player on the server.",
		noun:     "Player",
		also:     []string{"victim_player", "attacker_player", "target_player", "healer_player"},
		interned: true,
	},
	entityClass,
	{
		name:    "WorldObject",
		doc:     "WorldObject is one model, text, particle effect or fog box the mod placed\nin the world.",
		parent:  entityClass,
		field:   "object",
		alias:   "id",
		goAlias: "ID",
		noun:    "Object",
		scenery: true,
	},
	{
		name:   "Npc",
		doc:    "Npc is one unit the mod spawned.",
		parent: entityClass,
		field:  "npc",
		noun:   "Npc",
	},
	{
		name:   "Pickup",
		doc:    "Pickup is one pickup the mod placed.",
		parent: entityClass,
		field:  "pickup",
		noun:   "Pickup",
	},
}

// keyed returns the class that declares the number c holds: its parent, or c
// itself.
func (c *class) keyed() *class {
	if c.parent != nil {
		return c.parent
	}
	return c
}

// extended reports whether another class extends c.
func (c *class) extended() bool {
	return slices.ContainsFunc(classes, func(other *class) bool { return other.parent == c })
}

// holds returns the class whose value f is, or nil.
func (f *field) holds() *class {
	if f.class != nil {
		return f.class
	}
	if f.message != nil || f.enum != nil || f.repeated {
		return nil
	}
	for _, c := range classes {
		if c.field == f.name || slices.Contains(c.also, f.name) {
			return c
		}
	}
	return nil
}

// receiver returns the class m is a method of, or nil for a free function.
func (m *method) receiver() *class {
	if len(m.request.fields) == 0 {
		return nil
	}
	for _, c := range classes {
		if slices.Contains(c.calls, m.name) {
			return c
		}
	}
	return m.request.fields[0].holds()
}

// result returns f, the field holding m's result, marked with the class that
// lists m as making its values.
func (m *method) result(f *field) *field {
	for _, c := range classes {
		if slices.Contains(c.makes, m.name) {
			made := *f
			made.class = c
			return &made
		}
	}
	return f
}
