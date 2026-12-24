package schema

import "slices"

// Class is a kind of thing a mod addresses by a number the host gives it. A
// request whose first field holds the class, or whose method name appears in
// Methods, calls a method of the class.
type Class struct {
	// Name is the class's name in every language.
	Name string
	// Doc is its comment.
	Doc string
	// Parent is the class this one extends, or nil. A class with a parent holds
	// the parent's number and inherits every method of the parent.
	Parent *Class
	// Key is the member that holds the number, in lowerCamel form.
	Key string
	// KeyDoc is the member's comment.
	KeyDoc string
	// GoKey is the member's Go name.
	GoKey string
	// GoType is the member's Go type.
	GoType string
	// Alias is a deprecated name of the key in script languages, or empty.
	Alias string
	// GoAlias is a deprecated name of the key in Go, or empty.
	GoAlias string
	// Noun is the word a method name drops, such as Object in MoveObject.
	Noun string
	// Fields are the names of the fields that hold the class, such as the two
	// players of a kill.
	Fields []string
	// Methods are the Host method names that belong to the class although their
	// first field's name does not say so.
	Methods []string
	// Makes are the Host method names whose single response field is wrapped as
	// this class although its field name does not say so.
	Makes []string
	// Interned gives each connection that holds the number its own value, so ==
	// tells whether two values are the same thing and a value that comes back for
	// a new holder never finds the old one's entry in a table. Languages that
	// compare objects by identity keep one object per holder and release it when
	// the holder changes; Go's value carries a count of the holders, kept by hand
	// beside the library's player list.
	Interned bool
	// Scenery marks a class whose values are never a player's hero, so moving or
	// removing one leaves every Pawn the mod read in the event as it was.
	Scenery bool
	// Extended reports whether another class extends this one.
	Extended bool
	// Calls are the class's methods in schema order.
	Calls []*Call
}

// Keyed returns the class that declares the number c holds: its parent, or c
// itself.
func (c *Class) Keyed() *Class {
	if c.Parent != nil {
		return c.Parent
	}
	return c
}

// newClasses returns the classes of the mod libraries, each after its parent,
// without their calls.
func newClasses() []*Class {
	entity := &Class{
		Name:     "Entity",
		Doc:      "Entity is one entity in the world, by its entity handle. Any live entity\ncan be moved and pushed; the mod hides, shows and removes only its own.",
		Key:      "entity",
		KeyDoc:   "entity is the entity's handle, as traces and damage events report it.",
		GoKey:    "Handle",
		GoType:   "uint32",
		Noun:     "Entity",
		Methods:  []string{"MoveEntity", "PushEntity", "RemoveEntity", "SetEntityHidden", "ShowEntityOnlyTo", "ShowEntityToAll"},
		Makes:    []string{"CreateEntity"},
		Extended: true,
	}
	return []*Class{
		{
			Name: "Player", Doc: "Player addresses one connected player by their server slot.",
			Key: "slot", KeyDoc: "slot identifies the player on the server.", GoKey: "Slot", GoType: "int32", Noun: "Player",
			Fields:   []string{"player", "victim_player", "attacker_player", "target_player", "healer_player"},
			Interned: true,
		},
		entity,
		{
			Name: "WorldObject", Doc: "WorldObject is one model, text, particle effect or fog box the mod placed\nin the world.",
			Parent: entity, Alias: "id", GoAlias: "ID", Noun: "Object",
			Fields: []string{"object"}, Scenery: true,
		},
		{
			Name: "Npc", Doc: "Npc is one unit the mod spawned.",
			Parent: entity, Noun: "Npc",
			Fields: []string{"npc"},
		},
		{
			Name: "Pickup", Doc: "Pickup is one pickup the mod placed.",
			Parent: entity, Noun: "Pickup",
			Fields: []string{"pickup"},
		},
	}
}

// classOf returns which of classes the scalar field f holds, or nil.
func classOf(classes []*Class, f *Field) *Class {
	// Only one number names a thing.
	if f.Message != nil || f.Enum != nil || f.Repeated {
		return nil
	}

	// Find the class that lists the field's name.
	i := slices.IndexFunc(classes, func(c *Class) bool { return slices.Contains(c.Fields, f.Name) })
	if i < 0 {
		return nil
	}
	return classes[i]
}

// receiverOf returns the class m is a method of, or nil for a free function.
func receiverOf(classes []*Class, m *Method) *Class {
	if m.Request.IsEmpty() {
		return nil
	}
	for _, c := range classes {
		if slices.Contains(c.Methods, m.Name) {
			return c
		}
	}
	return m.Request.Fields[0].Class
}

// resultOf returns f, the field holding m's result, marked with the class that
// lists m as making its values.
func resultOf(classes []*Class, m *Method, f *Field) *Field {
	for _, c := range classes {
		if slices.Contains(c.Makes, m.Name) {
			made := *f
			made.Class = c
			return &made
		}
	}
	return f
}
