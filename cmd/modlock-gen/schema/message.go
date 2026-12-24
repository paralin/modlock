package schema

import "slices"

// Message is one protobuf message.
type Message struct {
	// Name is the message's name in the mod libraries, nested names joined by
	// underscores as the generated code joins them, such as Pawn_Hero.
	Name string
	// Full is its full name, such as .modlock.geometry.Vec3.
	Full string
	// Doc is its comment.
	Doc string
	// File is the file that declares it.
	File *File
	// Fields are its fields in declaration order.
	Fields []*Field
	// Oneofs are its oneofs, without those proto3 optional fields carry.
	Oneofs []*Oneof
	// MapEntry marks the entry message of a map field, which holds its key and
	// value.
	MapEntry bool
	// Input marks a message a mod writes.
	Input bool
	// Output marks a message a mod reads.
	Output bool
	// Receiver is the field an options message leaves out, because the call is a
	// method of the class the field holds, or nil.
	Receiver *Field
}

// IsEmpty reports whether m has no fields.
func (m *Message) IsEmpty() bool {
	return len(m.Fields) == 0
}

// IsUnion reports whether m holds only one oneof, which each language
// represents as a union of its cases' types.
func (m *Message) IsUnion() bool {
	return len(m.Oneofs) == 1 && len(m.Oneofs[0].Fields) == len(m.Fields)
}

// IsBareUnion reports whether m is a union a mod passes as its case's bare
// value.
func (m *Message) IsBareUnion() bool {
	return m.IsUnion() && !m.Oneofs[0].Keyed()
}

// Union returns the oneof a union holds.
func (m *Message) Union() *Oneof {
	return m.Oneofs[0]
}

// Public reports whether a mod names m.
func (m *Message) Public() bool {
	return m.Input || m.Output
}

// Mapped returns the name of the library type m maps to, or empty for a message
// the generator writes.
func (m *Message) Mapped() string {
	switch m.Full {
	case ".modlock.geometry.Vec3":
		return "Vector"
	case ".modlock.geometry.EulerAngles":
		return "Angles"
	}
	return ""
}

// Members returns what a mod sees of m in declaration order: its fields but
// Receiver, and each oneof once in place of its fields.
func (m *Message) Members() []*Member {
	var members []*Member
	for _, f := range m.Fields {
		switch {
		case f == m.Receiver:
		case f.Oneof == nil:
			members = append(members, &Member{Message: m, Field: f})
		case f == f.Oneof.Fields[0]:
			members = append(members, &Member{Message: m, Oneof: f.Oneof})
		}
	}
	return members
}

// Field returns the field of m named name, or nil.
func (m *Message) Field(name string) *Field {
	i := slices.IndexFunc(m.Fields, func(f *Field) bool { return f.Name == name })
	if i < 0 {
		return nil
	}
	return m.Fields[i]
}
