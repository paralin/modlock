package schema

import "slices"

// Class is a kind of thing a mod addresses by a number the host gives it. A
// request whose first field holds the class calls a method of the class.
type Class struct {
	// Name is the class's name in every language.
	Name string
	// Doc is its comment.
	Doc string
	// Key is the member that holds the number, in lowerCamel form.
	Key string
	// KeyDoc is the member's comment.
	KeyDoc string
	// GoKey is the member's Go name.
	GoKey string
	// GoType is the member's Go type.
	GoType string
	// Noun is the word a method name drops, such as Object in MoveObject.
	Noun string
	// Fields are the names of the fields that hold the class, such as the two
	// players of a kill.
	Fields []string
	// Interned gives each connection that holds the number its own value, so ==
	// tells whether two values are the same thing and a value that comes back for
	// a new holder never finds the old one's entry in a table. Languages that
	// compare objects by identity keep one object per holder and release it when
	// the holder changes; Go's value carries a count of the holders, kept by hand
	// beside the library's player list.
	Interned bool
	// Calls are the class's methods in schema order.
	Calls []*Call
}

// newClasses returns the classes of the mod libraries, without their calls.
func newClasses() []*Class {
	return []*Class{
		{
			Name: "Player", Doc: "Player addresses one connected player by their server slot.",
			Key: "slot", KeyDoc: "slot identifies the player on the server.", GoKey: "Slot", GoType: "int32", Noun: "Player",
			Fields:   []string{"player", "victim_player", "attacker_player", "target_player", "healer_player"},
			Interned: true,
		},
		{
			Name: "WorldObject", Doc: "WorldObject is one object the mod placed in the world.",
			Key: "id", KeyDoc: "id identifies the object among the mod's objects.", GoKey: "ID", GoType: "uint32", Noun: "Object",
			Fields: []string{"object"},
		},
		{
			Name: "Npc", Doc: "Npc is one unit the mod spawned.",
			Key: "entity", KeyDoc: "entity is the unit's entity handle, as damage events report it.", GoKey: "Entity", GoType: "uint32", Noun: "Npc",
			Fields: []string{"npc"},
		},
		{
			Name: "Pickup", Doc: "Pickup is one pickup the mod placed.",
			Key: "entity", KeyDoc: "entity is the pickup's entity handle.", GoKey: "Entity", GoType: "uint32", Noun: "Pickup",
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
