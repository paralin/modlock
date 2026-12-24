package entity

// Designer is one designer name a mod creates through a typed constructor.
type Designer struct {
	// Name is the designer name, such as npc_trooper_boss.
	Name string
	// Class is the schema class that implements it.
	Class string
	// Keys is its data description.
	Keys *KeyMap
	// Subclass is the game data entry an entity of the name needs to survive its
	// spawn, or empty when it needs none.
	Subclass string
}
