// Package sdk generates each language's mod library, the host's dispatch and the
// SDK's type reference from the Host and Mod services in src/wasm/wasm.proto,
// the single source of the boundary between the game and a mod. The top of that
// file states the conventions the libraries follow.
package sdk

import (
	"slices"

	"github.com/aperturerobotics/protobuf-go-lite/types/descriptorpb"
	"github.com/pkg/errors"
)

// schemaFile is the file that declares the services.
const schemaFile = "src/wasm/wasm.proto"

// heroFields are the fields, by message and field name, that name a hero by the
// game's name and are arguments a mod writes.
var heroFields = [][2]string{
	{".modlock.wasm.PrecacheOptions", "heroes"},
	{".modlock.wasm.abilities.HeroBuildRequest", "hero"},
	{".modlock.wasm.players.BotOptions", "hero_name"},
	{".modlock.wasm.players.SelectHeroRequest", "hero_name"},
}

// serviceMessages are the requests and responses of the services a host
// provides outside Modlock that the handwritten libraries call, by full name.
var serviceMessages = []string{
	".modlock.wasm.scores.ScoreReport",
	".modlock.wasm.scores.MatchReport",
	".modlock.wasm.scores.BoardQuery",
	".modlock.wasm.scores.BoardPage",
}

// Schema is the boundary the two services declare, resolved for the writers,
// which must not change it.
type Schema struct {
	// File is the file that declares the services, Call and Reply.
	File *File
	// Messages are the messages of every file in schema order.
	Messages []*Message
	// Enums are the enums of every file in schema order.
	Enums []*Enum
	// Classes are the classes with their calls.
	Classes []*Class
	// Calls are the Host methods the libraries generate, in schema order.
	Calls []*Call
	// Events are the Mod methods in schema order.
	Events []*Method
	// Parts are the parts of the host in file order.
	Parts []*Part
	// HostDoc is the Host service's comment.
	HostDoc string
	// ModDoc is the Mod service's comment.
	ModDoc string
	// Python is what the Python library encodes and decodes.
	Python *Codec
	// Luau is what the Luau library encodes and decodes.
	Luau *Codec
}

// NewSchema resolves the schema from a compiled descriptor set that holds source
// info and the text of the file that assigns each Host call to a part.
func NewSchema(set *descriptorpb.FileDescriptorSet, parts string) (*Schema, error) {
	// Read the declarations and the two services.
	r := newReader()
	if err := r.read(set); err != nil {
		return nil, err
	}
	host, mod := r.services["Host"], r.services["Mod"]
	if host == nil || mod == nil {
		return nil, errors.Errorf("%s must declare the Host and Mod services", schemaFile)
	}
	s := r.schema
	s.HostDoc, s.ModDoc, s.Events = host.doc, mod.doc, mod.methods

	// Assign every Host call to a part.
	var err error
	if s.Parts, err = parseParts(parts, host.methods); err != nil {
		return nil, err
	}

	// Mark the fields that name a hero.
	for _, name := range heroFields {
		m := r.messages[name[0]]
		if m == nil || m.Field(name[1]) == nil || m.Field(name[1]).Kind != "string" {
			return nil, errors.Errorf("hero field %s.%s: no such string field", name[0], name[1])
		}
		m.Field(name[1]).Hero = true
	}

	// Present each Host method as a call, or keep it for the handwritten part.
	byHand := map[string][]*Message{}
	var called []*Message
	for _, m := range host.methods {
		if skipped[m.Name] {
			byHand[m.Name] = []*Message{m.Request, m.Response}
			continue
		}
		c, err := newCall(m)
		if err != nil {
			return nil, err
		}
		s.Calls = append(s.Calls, c)
		if c.Class != nil {
			c.Class.Calls = append(c.Class.Calls, c)
		}
		called = append(called, m.Request, m.Response)
	}
	s.mark()

	// Resolve what the script codecs carry past the calls: the envelopes, the
	// events and the services outside Modlock, whose messages keep absence.
	services := newReach()
	for _, name := range serviceMessages {
		m := r.messages[name]
		if m == nil {
			return nil, errors.Errorf("service message %s: no such message", name)
		}
		services.addMessage(m)
	}
	for m := range services.messages {
		called = append(called, m)
		for _, f := range m.Fields {
			f.Absent = f.Absent || f.Message != nil && !f.Repeated
		}
	}
	for _, name := range []string{"Call", "Reply", "Empty"} {
		m := r.messages["."+s.File.Package+"."+name]
		if m == nil {
			return nil, errors.Errorf("%s must declare %s", schemaFile, name)
		}
		called = append(called, m)
	}
	for _, m := range s.Events {
		called = append(called, m.Request, m.Response)
	}
	s.Luau = s.codec(called, byHand["Ui"])
	s.Python = s.codec(called, byHand["Ui"], byHand["Players"])
	return s, nil
}

// mark marks the messages and enums a mod writes and reads through the calls
// and events, and the results that may be absent.
func (s *Schema) mark() {
	// Follow the arguments and results of the calls.
	in, out := newReach(), newReach()
	for _, c := range s.Calls {
		if c.Options {
			in.addMessage(c.Request)
		}
		for _, p := range c.Params {
			for _, f := range p.Fields() {
				in.addField(f)
			}
		}
		if f := c.Result; f != nil {
			out.addField(f)
			f.Absent = f.Message != nil && !f.Repeated && !f.Message.IsBareUnion()
		}
	}

	// A mod reads an event and writes its answer.
	for _, m := range s.Events {
		if !m.Request.IsEmpty() {
			out.addMessage(m.Request)
		}
		if !m.Response.IsEmpty() {
			in.addMessage(m.Response)
		}
	}

	// Record both directions on the declarations.
	for m := range in.messages {
		m.Input = true
	}
	for e := range in.enums {
		e.Input = true
	}
	for m := range out.messages {
		m.Output = true
	}
	for e := range out.enums {
		e.Output = true
	}
}

// codec returns what a script library encodes or decodes: everything roots
// reach.
func (s *Schema) codec(roots ...[]*Message) *Codec {
	reached := newReach(slices.Concat(roots...)...)
	return &Codec{
		Messages: filter(s.Messages, func(m *Message) bool { return reached.messages[m] }),
		Enums:    filter(s.Enums, func(e *Enum) bool { return reached.enums[e] && !e.Public() }),
	}
}

// PublicMessages returns the messages the libraries declare a type for.
func (s *Schema) PublicMessages() []*Message {
	return filter(s.Messages, func(m *Message) bool { return m.Public() && m.Mapped() == "" })
}

// PublicEnums returns the enums the libraries declare a type for.
func (s *Schema) PublicEnums() []*Enum {
	return filter(s.Enums, (*Enum).Public)
}

// filter returns the items keep accepts.
func filter[T any](items []T, keep func(T) bool) []T {
	var kept []T
	for _, item := range items {
		if keep(item) {
			kept = append(kept, item)
		}
	}
	return kept
}
