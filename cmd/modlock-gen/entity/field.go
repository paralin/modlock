package entity

import "github.com/paralin/modlock/cmd/modlock-gen/lang"

// Field is one field a class declares and how the host reads it.
type Field struct {
	// Name is the field's schema name, such as m_iHealth.
	Name string
	// Wire is the field type the host reads, such as int32, or for a list the
	// type of one element.
	Wire string
	// List marks a field that holds a list of Wire. A list of handles or angles
	// presents each element as the number or vector the host reads.
	List bool
	// Angles marks a vector the library presents as pitch, yaw and roll.
	Angles bool
	// Target names the entity class a handle points to, or is empty.
	Target string
}

// Type returns the type of f in l.
func (f *Field) Type(l *lang.Language) string {
	switch {
	case f.List:
		return l.ListOf(l.Scalar(f.Wire))
	case f.Angles:
		return l.Angles
	case f.Target != "":
		return f.Target
	}
	return l.Scalar(f.Wire)
}

// Entry returns f's entry in the class descriptions of Luau and Python: angles,
// the class its handle names, its FieldType, or list: and the FieldType of its
// elements.
func (f *Field) Entry() string {
	switch {
	case f.List:
		return "list:" + f.Wire
	case f.Angles:
		return "angles"
	case f.Target != "":
		return f.Target
	}
	return f.Wire
}
