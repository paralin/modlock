package entity

// Variable is one console variable or command a library names.
type Variable struct {
	// Name is the variable or command, such as sv_cheats.
	Name string
	// Doc is its help text as a sentence, or empty.
	Doc string
	// Type is a variable's Go value type, or empty for a command.
	Type string
}

// Kind returns the kind a script library types v by, which holds every number
// alike.
func (v *Variable) Kind() string {
	if goNumbers[v.Type] != "" {
		return "number"
	}
	return v.Type
}
