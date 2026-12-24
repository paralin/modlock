package schema

import (
	"regexp"
	"slices"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/src/wasm/sdk"
)

// compoundWord matches a name of two or more capitalized words, such as
// PlayerReturned, as a comment writes an event, a call or a field. A plain
// capitalized word may only start a sentence.
var compoundWord = regexp.MustCompile(`\b[A-Z][a-z0-9]+(?:[A-Z][a-z0-9]*)+\b`)

// Event is one Mod method as a library offers it to a mod.
type Event struct {
	*Method
	// Subscription is the subscription's name in snake_case, such as
	// player_join, or empty for an event only the library hears.
	Subscription string
	// Fields are the event's fields a handler takes in place of the event.
	Fields []*Field
	// Key is the field a handler is registered under, or nil.
	Key *Field
	// Failure is the field that reaches a handler as an error, or nil.
	Failure *Field
	// Flags is the StartResult field that asks for the event, or nil for one the
	// host always sends.
	Flags *Field
	// schema resolves the names the comment uses.
	schema *Schema
}

// newEvent resolves the Mod method m, whose options check has accepted.
func newEvent(s *Schema, m *Method, result *Message) *Event {
	// Name the fields the options refer to by the request's own declarations.
	e := &Event{Method: m, Subscription: m.Event.GetName(), schema: s, Key: m.Request.Field(m.Event.GetKey())}
	for _, name := range m.Event.GetFields() {
		e.Fields = append(e.Fields, m.Request.Field(name))
	}
	e.Failure = m.Request.Field(m.Event.GetFailure())
	e.Flags = result.Field(m.Event.GetFlag())
	return e
}

// Answered reports whether handlers answer the event and their answers combine
// into one.
func (e *Event) Answered() bool {
	return slices.ContainsFunc(e.Response.Fields, func(f *Field) bool { return f.Answer != sdk.Answer_ANSWER_NONE })
}

// Offered reports whether every library offers the event, not only the Go
// library.
func (e *Event) Offered() bool {
	return e.Subscription != "" && len(e.Event.GetOnly()) == 0
}

// SubscribeDoc returns the comment of the subscription, with every name it uses
// as spell gives it: a library's names of functions and of fields differ only in
// their case.
func (e *Event) SubscribeDoc(name string, spell func(string) string) string {
	doc := e.DocAs(name)
	doc = compoundWord.ReplaceAllStringFunc(doc, func(word string) string {
		// Name a field of the event or its answer.
		for _, m := range []*Message{e.Request, e.Response} {
			for _, f := range m.Fields {
				if lang.Camel(f.Name) == word {
					return spell(f.Name)
				}
			}
		}

		// Name another subscription.
		for _, other := range e.schema.Events {
			if other.Name == word && other.Subscription != "" {
				return spell("on_" + other.Subscription)
			}
		}
		return word
	})
	return e.schema.Spell(doc, spell)
}

// Spell returns doc with the name of each call as spell gives it, as a method of its
// class when it is one.
func (s *Schema) Spell(doc string, spell func(string) string) string {
	return compoundWord.ReplaceAllStringFunc(doc, func(word string) string {
		// Find the call the word names.
		i := slices.IndexFunc(s.Calls, func(c *Call) bool { return c.Name == word })
		if i < 0 {
			return word
		}

		// Put the class before a method.
		c := s.Calls[i]
		label := spell(lang.Snake(c.Label))
		if c.Class != nil {
			label = c.Class.Name + "." + label
		}
		return label
	})
}
