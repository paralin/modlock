package schema

// Handler is an event an element tells the mod of.
type Handler struct {
	// Name is its name without the on, such as press.
	Name string
	// Doc is its comment, which starts with its name in UpperCamel form.
	Doc string
	// Slot is what the libraries keep it as, such as number for a slider's change.
	Slot string
	// Arguments are what it takes after the player.
	Arguments []Argument
	// Required marks one a mod must set.
	Required bool
}

// Argument is one argument of a handler.
type Argument struct {
	// Name is its name.
	Name string
	// Type is a scalar's, enum's or message's name, values for a list of numbers,
	// or json for a value of any type.
	Type string
}
