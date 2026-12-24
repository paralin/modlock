package sdk

import "strings"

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
}

// DocAs returns m's comment for a library that names the method name.
func (m *Method) DocAs(name string) string {
	return rename(m.Doc, m.Name, name)
}

// rename replaces the leading word of doc, the schema's name for what it
// describes, with the name a language gives it.
func rename(doc, from, to string) string {
	if rest, ok := strings.CutPrefix(doc, from); ok && (rest == "" || rest[0] == ' ') {
		return to + rest
	}
	return doc
}
