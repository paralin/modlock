package schema

import (
	"strings"

	"github.com/paralin/modlock/src/wasm/sdk"
)

// Field is one field of a message.
type Field struct {
	// Name is the field's name in the schema, such as max_health.
	Name string
	// Doc is its comment.
	Doc string
	// Number is its field number.
	Number int32
	// Kind is its protobuf type, such as int32, message or enum.
	Kind string
	// Repeated marks a repeated field.
	Repeated bool
	// Optional marks a field marked optional.
	Optional bool
	// Oneof is the oneof holding the field, or nil.
	Oneof *Oneof
	// Message is the field's type when it holds a message.
	Message *Message
	// Enum is the field's type when it holds an enum.
	Enum *Enum
	// Class is the class whose number the field holds, or nil.
	Class *Class
	// Prop says how the value is written and what bounds it, and is never nil.
	Prop *sdk.Prop
	// Answer says how the answers of an event's handlers become one.
	Answer sdk.Answer
	// Element is the element an input's case draws, or nil.
	Element *sdk.Element
	// Root marks a field that counts on a tree's root alone, or is nil.
	Root *sdk.Root
	// Report is the console command a report's case is, or nil.
	Report *sdk.Report
	// Absent marks a message field the script libraries decode to their nil
	// value when the host leaves it out.
	Absent bool
}

// IsHero reports whether f names a hero by the game's name, such as hero_nano.
// The libraries take any name heroNamed accepts there, such as Calico, and send
// the game's name.
func (f *Field) IsHero() bool {
	return f.Prop.GetAs() == sdk.Prop_HERO
}

// IsMap reports whether f is a map field of a service outside Modlock, which
// the Luau and Python libraries hold as a table or dict. Other map fields, such
// as an interface node's variables, travel as the list of entries the interface
// modules build.
func (f *Field) IsMap() bool {
	return f.Repeated && f.Message != nil && f.Message.MapEntry && f.Message.File.IsService()
}

// IsUnion reports whether f holds a union message.
func (f *Field) IsUnion() bool {
	return f.Message != nil && f.Message.IsUnion()
}

// ScalarKind returns the kind a script language types f by: its protobuf type,
// or id for a 64-bit integer that identifies something.
func (f *Field) ScalarKind() string {
	if strings.HasSuffix(f.Kind, "64") && strings.HasSuffix(f.Name, "_id") {
		return "id"
	}
	return f.Kind
}

// TypeOf returns what JavaScript's typeof answers for a value of f.
func (f *Field) TypeOf() string {
	switch f.Kind {
	case "bool":
		return "boolean"
	case "string":
		return "string"
	case "message", "bytes":
		return "object"
	}
	if strings.HasSuffix(f.Kind, "64") {
		return "bigint"
	}
	return "number"
}

// IsPresent reports whether the script codecs keep an unset f apart from its
// zero value.
func (f *Field) IsPresent() bool {
	return f.Optional || f.Absent || f.Oneof != nil && f.Oneof.Keyed()
}
