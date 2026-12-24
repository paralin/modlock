package schema

// Property is one property of an element or a record.
type Property struct {
	// Name is its snake_case name in the libraries.
	Name string
	// Doc is its comment, which starts with the name in UpperCamel form.
	Doc string
	// Form is how the libraries write its value.
	Form Form
	// Field is the field that carries it, or nil for one that another property's
	// encoding reads, such as a style's scale.
	Field *Field
	// Choice is the names it takes, or nil.
	Choice *Choice
	// Record is the record it holds or lists, or nil.
	Record *Record
	// Or names the property that stands in when this one is unset, or is empty.
	Or string
	// Required marks a property a mod must set.
	Required bool
	// Hidden marks a field the encoder fills with no property of its own.
	Hidden bool
	// Grouped marks a field of the element's Group.
	Grouped bool
}
