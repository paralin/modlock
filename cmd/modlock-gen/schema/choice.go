package schema

// Choice is an enum whose values a mod names by text.
type Choice struct {
	// Name is its name in the libraries.
	Name string
	// Enum is the enum.
	Enum *Enum
	// Doc is its comment.
	Doc string
	// Named marks one every library declares as a type.
	Named bool
	// Options are the names it takes.
	Options []*Option
}

// Names returns c's names as spell gives them.
func (c *Choice) Names(spell func(string) string) []string {
	names := make([]string, len(c.Options))
	for i, o := range c.Options {
		names[i] = spell(o.Name)
	}
	return names
}

// Option is one name of a choice.
type Option struct {
	// Name is its snake_case name.
	Name string
	// Value is the enum value it stands for.
	Value *EnumValue
}
