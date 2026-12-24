package entity

// KeyMap is one data description: the key values it adds to its base's.
type KeyMap struct {
	// Name is the data description's class name, such as CBaseModelEntity.
	Name string
	// Base is the base data description, or nil.
	Base *KeyMap
	// Keys are the keys the map adds, embedded maps' included, leaving out a name
	// a base already has.
	Keys []Key

	// named holds the name of every key of the map and its bases.
	named map[string]bool
}
