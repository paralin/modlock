package sdk

// Enum is one protobuf enum.
type Enum struct {
	// Name is the enum's name in the mod libraries.
	Name string
	// Doc is its comment.
	Doc string
	// File is the file that declares it.
	File *File
	// Values are the values a mod names: every one but the unset *_UNKNOWN.
	Values []*EnumValue
	// Input marks an enum a mod writes.
	Input bool
	// Output marks an enum a mod reads.
	Output bool
}

// Public reports whether a mod names e.
func (e *Enum) Public() bool {
	return e.Input || e.Output
}

// Names returns the values' short names as spell gives them.
func (e *Enum) Names(spell func(string) string) []string {
	names := make([]string, len(e.Values))
	for i, v := range e.Values {
		names[i] = spell(v.Short)
	}
	return names
}
