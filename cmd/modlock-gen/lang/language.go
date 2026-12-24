// Package lang spells names, types and comments in the languages the generator
// writes, and renders the templates of the files it writes in them.
package lang

import (
	"fmt"
	"strings"
)

// Language spells the types and result values of one script language.
type Language struct {
	// Bool is the type of a boolean.
	Bool string
	// String is the type of text.
	String string
	// Bytes is the type of a byte string.
	Bytes string
	// Int is the type of an integer of at most 32 bits.
	Int string
	// Long is the type of a 64-bit integer.
	Long string
	// ID is the type of a 64-bit integer that identifies something.
	ID string
	// Float is the type of a floating point number.
	Float string
	// Vector is the library's vector type, as a module beside it names it.
	Vector string
	// Angles is the library's rotation type, as a module beside it names it.
	Angles string
	// List formats the type of a list from the type of its elements.
	List string
	// False is the false value.
	False string
	// Nil is the absent value.
	Nil string
	// Empty is the empty list.
	Empty string
	// Nullable is the suffix that lets a type hold Nil.
	Nullable string
	// Reserved holds the words the language forbids as a plain name.
	Reserved map[string]bool
}

// TypeScript spells the TypeScript library.
var TypeScript = &Language{
	Bool: "boolean", String: "string", Bytes: "Uint8Array", Int: "number", Long: "bigint", ID: "bigint", Float: "number",
	Vector: "Vector", Angles: "Angles", List: "%s[]", False: "false", Nil: "undefined", Empty: "[]", Nullable: " | undefined",
}

// Luau spells the Luau library, which holds a 64-bit id as a decimal string
// because a number cannot hold every id exactly.
var Luau = &Language{
	Bool: "boolean", String: "string", Bytes: "string", Int: "number", Long: "number", ID: "string", Float: "number",
	Vector: "modlock.Vector", Angles: "modlock.Angles", List: "{ %s }", False: "false", Nil: "nil", Empty: "{}", Nullable: "?",
	Reserved: words(`and break do else elseif end false for function if in local nil not or repeat return then
		true until while`),
}

// Python spells the Python library.
var Python = &Language{
	Bool: "bool", String: "str", Bytes: "bytes", Int: "int", Long: "int", ID: "int", Float: "float",
	Vector: "Vector", Angles: "Angles", List: "list[%s]", False: "False", Nil: "None", Empty: "[]", Nullable: " | None",
	Reserved: words(`False None True and as assert async await break class continue def del elif else except finally
		for from global if import in is lambda nonlocal not or pass raise return try while with yield`),
}

// Scalar returns the type of a value of kind: a protobuf scalar such as
// fixed64, a schema field type such as float32, an entity value such as text,
// or id, a 64-bit integer that identifies something.
func (l *Language) Scalar(kind string) string {
	switch kind {
	case "bool", "boolean":
		return l.Bool
	case "string", "text":
		return l.String
	case "bytes":
		return l.Bytes
	case "double", "float", "float32", "float64", "number":
		return l.Float
	case "int64", "uint64", "sint64", "fixed64", "sfixed64":
		return l.Long
	case "id":
		return l.ID
	case "vector":
		return l.Vector
	case "angles":
		return l.Angles
	}
	return l.Int
}

// ListOf returns the type of a list of elements of type element.
func (l *Language) ListOf(element string) string {
	return fmt.Sprintf(l.List, element)
}

// Name returns name as an identifier, with an underscore after a reserved
// word.
func (l *Language) Name(name string) string {
	if l.Reserved[name] {
		return name + "_"
	}
	return name
}

// Key returns name as a key of a table type or constructor.
func (l *Language) Key(name string) string {
	if l.Reserved[name] {
		return fmt.Sprintf("[%q]", name)
	}
	return name
}

// words returns the space separated words of text as a set.
func words(text string) map[string]bool {
	set := map[string]bool{}
	for word := range strings.FieldsSeq(text) {
		set[word] = true
	}
	return set
}
