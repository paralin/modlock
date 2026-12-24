package schema

import (
	"strings"

	"github.com/paralin/modlock/src/wasm/sdk"
)

// Method is one method of a service.
type Method struct {
	// Name is the method's name in the schema.
	Name string
	// Doc is its comment.
	Doc string
	// Request is the message it takes.
	Request *Message
	// Response is the message it answers with.
	Response *Message
	// ReadOnly marks a method that changes nothing in the game, so a reader may
	// keep what it read before it.
	ReadOnly bool
	// Deprecated marks a method the host still answers for older mods, which the
	// libraries no longer call.
	Deprecated bool
	// Call describes a Host method, or is nil for a Mod method.
	Call *sdk.Call
	// Event describes a Mod method, or is nil for a Host method.
	Event *sdk.Event
}

// DocAs returns m's comment for a library that names the method name.
func (m *Method) DocAs(name string) string {
	return Rename(m.Doc, m.Name, name)
}

// Rename replaces the leading word of doc, the schema's name for what it
// describes, with the name a language gives it.
func Rename(doc, from, to string) string {
	if rest, ok := strings.CutPrefix(doc, from); ok && (rest == "" || rest[0] == ' ') {
		return to + rest
	}
	return doc
}
