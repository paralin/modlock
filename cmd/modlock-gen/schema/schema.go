// Package schema reads the boundary between the game and a mod from the Host and
// Mod services in src/wasm/wasm.proto, its single source, with the options that
// annotate it and the tables, rules and reports beside this file. Load compiles
// and reads the files, resolves what the writers of package emit need and
// refuses a schema that contradicts itself. The top of wasm.proto states the
// conventions the libraries follow.
package schema

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/aperturerobotics/protobuf-go-lite/types/descriptorpb"
	"github.com/pkg/errors"
)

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
	// Methods are the Host methods in schema order, those the libraries call by
	// hand included.
	Methods []*Method
	// Events are the Mod methods in schema order.
	Events []*Event
	// Parts are the parts of the host in the order the options declare them.
	Parts []*Part
	// Rules are the rules for a name.
	Rules []*EnumValue
	// Tables are the tables, limits and lists by the enum that declares each.
	Tables map[string]*Enum
	// Theme are the tables of the HUD kit's tokens, in schema order.
	Theme []*Enum
	// Interface is what a mod draws, before a library's gaps.
	Interface *Interface
	// Gaps are the names each library lacks.
	Gaps Gaps
	// Reports are the commands a player's client reports with.
	Reports []*Report
	// HostDoc is the Host service's comment.
	HostDoc string
	// ModDoc is the Mod service's comment.
	ModDoc string
	// Python is what the Python library encodes and decodes.
	Python *Codec
	// Luau is what the Luau library encodes and decodes.
	Luau *Codec
}

// Load compiles and resolves the schema under root, the repository, with the gaps
// of the libraries.
func Load(ctx context.Context, root string) (*Schema, error) {
	// Resolve the schema.
	set, err := Compile(ctx, root)
	if err != nil {
		return nil, err
	}
	s, err := Resolve(set)
	if err != nil {
		return nil, err
	}

	// Read what each library lacks.
	gaps, err := os.ReadFile(filepath.Join(root, gapsFile))
	if err != nil {
		return nil, err
	}
	s.Gaps, err = ParseGaps(string(gaps), s.Interface)
	return s, errors.Wrap(err, gapsFile)
}

// Resolve resolves the schema from a compiled descriptor set that holds source
// info and options.
func Resolve(set *descriptorpb.FileDescriptorSet) (*Schema, error) {
	// Read the declarations and the two services.
	r := newReader()
	if err := r.read(set, (*File).isBoundary); err != nil {
		return nil, err
	}
	host, mod, call := r.services["Host"], r.services["Mod"], r.messages[".modlock.wasm.Call"]
	if host == nil || mod == nil || call == nil {
		return nil, errors.Errorf("%s must declare the Host and Mod services and Call", boundaryFile)
	}
	s := &Schema{
		File: call.File, Messages: r.ordered, Enums: r.orderedEnums, Classes: r.classes,
		Methods: host.methods, HostDoc: host.doc, ModDoc: mod.doc,
	}

	// Read what only the generator reads, whose names stay out of the libraries.
	if err := s.readOwn(set, r.enums); err != nil {
		return nil, err
	}

	// Refuse options that contradict the schema before resolving them.
	result := r.messages[".modlock.wasm.StartResult"]
	if err := s.check(mod.methods, result); err != nil {
		return nil, err
	}
	var err error
	if s.Interface, err = newInterface(r.messages, r.enums); err != nil {
		return nil, err
	}
	s.Parts = partsOf(host.methods)
	for _, m := range mod.methods {
		s.Events = append(s.Events, newEvent(s, m, result))
	}

	// Present each Host method as a call, or keep it for the handwritten part.
	byHand := map[string][]*Message{}
	var called []*Message
	for _, m := range host.methods {
		if m.Deprecated {
			continue
		}
		if m.Call.GetByHand() {
			byHand[m.Name] = []*Message{m.Request, m.Response}
			continue
		}
		c, err := newCall(s.Classes, m)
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
			return nil, errors.Errorf("%s must declare %s", boundaryFile, name)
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

// readOwn reads the rules, tables and reports, which only the generator reads. A
// report may hold one of enums, the boundary's.
func (s *Schema) readOwn(set *descriptorpb.FileDescriptorSet, enums map[string]*Enum) error {
	// Read them apart from the boundary, whose names they may repeat.
	r, options := newReader(), newReader()
	maps.Copy(r.enums, enums)
	if err := r.read(set, (*File).isOwn); err != nil {
		return err
	}
	if err := options.read(set, func(f *File) bool { return f.Path == sdkFile }); err != nil {
		return err
	}

	// Keep the tables by name, and the theme's in order.
	s.Tables = map[string]*Enum{}
	for _, e := range r.orderedEnums {
		s.Tables[e.Name] = e
		if e.Table != nil && e.File.Path == ownDir+"theme.proto" {
			s.Theme = append(s.Theme, e)
		}
	}

	// Keep the rules that have a shape.
	rules, reports := options.enums[".modlock.wasm.sdk.Rule"], r.messages[".modlock.wasm.schema.Report"]
	if rules == nil || reports == nil {
		return errors.New("the schema must declare Rule and Report")
	}
	s.Rules = filter(rules.Values, func(v *EnumValue) bool { return v.Shape != nil })

	// Name each report's command.
	for _, f := range reports.Fields {
		if f.Report.GetCommand() == "" {
			return errors.Errorf("report %s needs a command", f.Name)
		}
		s.Reports = append(s.Reports, &Report{Report: f.Report, Name: f.Name, Doc: f.Doc, Message: f.Message})
	}
	return nil
}

// Rule returns the rule numbered number, or nil for none.
func (s *Schema) Rule(number int32) *EnumValue {
	i := slices.IndexFunc(s.Rules, func(v *EnumValue) bool { return v.Number == number })
	if i < 0 {
		return nil
	}
	return s.Rules[i]
}

// Bounded returns the boundary's messages that bound a field.
func (s *Schema) Bounded() []*Message {
	return filter(s.Messages, func(m *Message) bool {
		return slices.ContainsFunc(m.Fields, func(f *Field) bool {
			return f.Prop.GetMax() != 0 || f.Prop.GetCount() != 0 || f.Prop.Least != nil || f.Prop.Most != nil
		})
	})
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
