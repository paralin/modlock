package schema

import (
	"regexp"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
)

// upperWord matches a word that starts with a capital, as a comment in the
// schema writes a field's name.
var upperWord = regexp.MustCompile(`\b[A-Z]\w*\b`)

// Member is one member of a message or one positional argument of a call: a
// field, or a oneof standing for its fields.
type Member struct {
	// Message is the message that declares the member.
	Message *Message
	// Field is the field, or nil for a oneof.
	Field *Field
	// Oneof is the oneof, or nil for a field.
	Oneof *Oneof
}

// Name returns the member's name in the schema.
func (m *Member) Name() string {
	if m.Oneof != nil {
		return m.Oneof.Name
	}
	return m.Field.Name
}

// Fields returns the fields the member stands for.
func (m *Member) Fields() []*Field {
	if m.Oneof != nil {
		return m.Oneof.Fields
	}
	return []*Field{m.Field}
}

// Optional reports whether a call may leave the member out as an argument.
func (m *Member) Optional() bool {
	return m.Oneof == nil && (m.Field.Optional || m.Field.Repeated)
}

// Omissible reports whether the member's type lets a mod leave it out, or lets
// the host leave out an enum value the library has no name for.
func (m *Member) Omissible() bool {
	switch {
	case m.Oneof != nil, m.Field.Optional:
		return true
	case m.Field.Repeated:
		// The decoder always fills a list a mod only reads.
		return m.Message.Input
	}
	return m.Field.Enum != nil && m.Message.Output
}

// Doc returns the member's comment, with the names of the message's fields as
// spell gives them.
func (m *Member) Doc(spell func(string) string) string {
	// Lead a oneof's comment with its name in the library.
	doc := ""
	if m.Oneof != nil {
		doc = Rename(m.Oneof.Doc, lang.Camel(m.Oneof.Name), spell(m.Oneof.Name))
	} else {
		doc = m.Field.Doc
	}

	// Respell each field the comment names.
	names := make(map[string]string, len(m.Message.Fields))
	for _, f := range m.Message.Fields {
		names[lang.Camel(f.Name)] = spell(f.Name)
	}
	return upperWord.ReplaceAllStringFunc(doc, func(word string) string {
		if name, ok := names[word]; ok {
			return name
		}
		return word
	})
}
