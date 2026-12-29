package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/aperturerobotics/protobuf-go-lite/types/descriptorpb"
)

// schema is the boundary the two services declare, with every message and
// enum they reach.
type schema struct {
	// messages holds each message by its full name, such as ".modlock.geometry.Vec3".
	messages map[string]*message
	// enums holds each enum by its full name.
	enums map[string]*enum
	// messageOrder and enumOrder list the messages and enums in schema
	// order, which the generated files follow.
	messageOrder []*message
	enumOrder    []*enum
	// host is the service the game serves to mods.
	host *service
	// mod is the service a mod serves to the game.
	mod *service
	// services are the requests and responses of the services a host
	// provides outside Modlock, which serviceMessages names.
	services []*message
	// parts are the parts of the host, each answering some Host calls.
	parts []*part
	// policies are the player-scope policies of every Host call, in service order.
	policies []callPolicy
	// file is the file that declares the services, Call and Reply.
	file *protoFile
}

// heroFields are the fields, by message and field name, that name a hero by
// the game's name and are arguments a mod writes.
var heroFields = []string{
	".modlock.wasm.PrecacheOptions.heroes",
	".modlock.wasm.abilities.HeroBuildRequest.hero",
	".modlock.wasm.players.BotOptions.hero_name",
	".modlock.wasm.players.SelectHeroRequest.hero_name",
}

// serviceMessages are the requests and responses of the services a host
// provides outside Modlock that the handwritten libraries call, by full name.
var serviceMessages = []string{
	".modlock.wasm.scores.ScoreReport",
	".modlock.wasm.scores.MatchReport",
	".modlock.wasm.scores.BoardQuery",
	".modlock.wasm.scores.BoardPage",
}

// readSchema builds the schema from a compiled descriptor set that includes
// source info, taking the services from the file named file.
func readSchema(set *descriptorpb.FileDescriptorSet, file string) (*schema, error) {
	// Read each file's messages and enums, which may name types of any other.
	s := &schema{messages: map[string]*message{}, enums: map[string]*enum{}}
	var boundary *fileReader
	for _, f := range set.GetFile() {
		r := newFileReader(s, f)
		r.readTypes()
		if f.GetName() == file {
			boundary = r
		}
	}
	if boundary == nil {
		return nil, fmt.Errorf("the descriptor set lacks %s", file)
	}
	s.file = boundary.file

	// Connect the types, then read the services that carry them.
	for _, step := range []func() error{
		s.checkNames, s.resolveTypes, s.markHeroes, s.findServiceMessages, boundary.readServices,
	} {
		if err := step(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// checkNames refuses two types with one short name. The mod libraries name
// every type by its short name alone, whatever its package.
func (s *schema) checkNames() error {
	// Remember the full name that took each short one.
	declared := map[string]string{}
	declare := func(name, full string) error {
		if other, ok := declared[name]; ok {
			return fmt.Errorf("%s and %s share the name %s", other, full, name)
		}
		declared[name] = full
		return nil
	}

	// Messages and enums share the short names.
	for _, m := range s.messageOrder {
		if err := declare(m.name, m.full); err != nil {
			return err
		}
	}
	for _, e := range s.enumOrder {
		if err := declare(e.name, e.full); err != nil {
			return err
		}
	}
	return nil
}

// resolveTypes finds the message or enum each field names as its type.
func (s *schema) resolveTypes() error {
	for _, m := range s.messageOrder {
		for _, f := range m.fields {
			if f.typeName == "" {
				continue
			}
			f.message, f.enum = s.messages[f.typeName], s.enums[f.typeName]
			if f.message == nil && f.enum == nil {
				return fmt.Errorf("field %s has unknown type %s", f.name, f.typeName)
			}
		}
	}
	return nil
}

// markHeroes marks the fields heroFields lists.
func (s *schema) markHeroes() error {
	for _, name := range heroFields {
		dot := strings.LastIndex(name, ".")
		m := s.messages[name[:dot]]
		if m == nil {
			return fmt.Errorf("hero field %s: no such message", name)
		}
		i := slices.IndexFunc(m.fields, func(f *field) bool { return f.name == name[dot+1:] })
		if i < 0 || m.fields[i].kind != descriptorpb.FieldDescriptorProto_TYPE_STRING {
			return fmt.Errorf("hero field %s: no such string field", name)
		}
		m.fields[i].hero = true
	}
	return nil
}

// findServiceMessages finds the messages serviceMessages lists.
func (s *schema) findServiceMessages() error {
	for _, name := range serviceMessages {
		m := s.messages[name]
		if m == nil {
			return fmt.Errorf("service message %s: no such message", name)
		}
		s.services = append(s.services, m)
	}
	return nil
}

// fileReader adds one schema file's declarations to a schema.
type fileReader struct {
	s      *schema
	source *descriptorpb.FileDescriptorProto
	file   *protoFile
	// docs holds the leading comment of each element by its source path.
	docs map[string]string
}

// newFileReader returns the reader of source's declarations into s.
func newFileReader(s *schema, source *descriptorpb.FileDescriptorProto) *fileReader {
	goPath, goName, _ := strings.Cut(source.GetOptions().GetGoPackage(), ";")
	return &fileReader{
		s:      s,
		source: source,
		file: &protoFile{
			path:   strings.TrimPrefix(source.GetName(), modulePath+"/"),
			pkg:    source.GetPackage(),
			goPath: goPath,
			goName: goName,
		},
		docs: comments(source),
	}
}

// readTypes adds the file's messages and enums. Each field keeps the name of
// its type until resolveTypes finds it.
func (r *fileReader) readTypes() {
	prefix := "." + r.source.GetPackage() + "."
	for i, m := range r.source.GetMessageType() {
		r.addMessage(m, m.GetName(), prefix+m.GetName(), fmt.Sprint(4, ".", i))
	}
	for i, e := range r.source.GetEnumType() {
		r.addEnum(e, e.GetName(), prefix+e.GetName(), fmt.Sprint(5, ".", i))
	}
}

// addMessage adds the message at source path path, then the types nested in
// it.
func (r *fileReader) addMessage(m *descriptorpb.DescriptorProto, name, full, path string) {
	// Decode the message and its declared oneofs and fields.
	msg := &message{name: name, full: full, file: r.file, doc: r.docs[path], mapEntry: m.GetOptions().GetMapEntry()}
	for i, o := range m.GetOneofDecl() {
		msg.oneofs = append(msg.oneofs, &oneof{name: o.GetName(), doc: r.docs[fmt.Sprint(path, ".8.", i)]})
	}
	for i, fd := range m.GetField() {
		f := &field{
			name:     fd.GetName(),
			number:   fd.GetNumber(),
			doc:      r.docs[fmt.Sprint(path, ".2.", i)],
			kind:     fd.GetType(),
			repeated: fd.GetLabel() == descriptorpb.FieldDescriptorProto_LABEL_REPEATED,
			optional: fd.GetProto3Optional(),
			typeName: fd.GetTypeName(),
		}
		if fd.OneofIndex != nil && !f.optional {
			f.oneof = msg.oneofs[fd.GetOneofIndex()]
			f.oneof.fields = append(f.oneof.fields, f)
		}
		msg.fields = append(msg.fields, f)
	}

	// Classify real unions before indexing nested declarations.
	msg.oneofs = realOneofs(msg.oneofs)
	if msg.isUnion() {
		msg.oneofs[0].keyed = msg.oneofs[0].sharesTypeOf()
	}
	r.s.messages[msg.full] = msg
	r.s.messageOrder = append(r.s.messageOrder, msg)
	for i, nested := range m.GetNestedType() {
		r.addMessage(nested, name+"_"+nested.GetName(), full+"."+nested.GetName(), fmt.Sprint(path, ".3.", i))
	}
	for i, nested := range m.GetEnumType() {
		r.addEnum(nested, name+"_"+nested.GetName(), full+"."+nested.GetName(), fmt.Sprint(path, ".4.", i))
	}
}

// addEnum adds the enum at source path path.
func (r *fileReader) addEnum(e *descriptorpb.EnumDescriptorProto, name, full, path string) {
	en := &enum{name: name, full: full, file: r.file, doc: r.docs[path]}
	for i, v := range e.GetValue() {
		en.values = append(en.values, &enumValue{name: v.GetName(), number: v.GetNumber(), doc: r.docs[fmt.Sprint(path, ".2.", i)]})
	}
	r.s.enums[en.full] = en
	r.s.enumOrder = append(r.s.enumOrder, en)
}

// readServices reads the Host and Mod services, which the file must declare
// beside Empty.
func (r *fileReader) readServices() error {
	// Read each service's methods.
	for i, sd := range r.source.GetService() {
		svc := &service{name: sd.GetName(), doc: r.docs[fmt.Sprint(6, ".", i)]}
		for j, md := range sd.GetMethod() {
			m := &method{
				name:       md.GetName(),
				doc:        r.docs[fmt.Sprint(6, ".", i, ".2.", j)],
				request:    r.s.messages[md.GetInputType()],
				response:   r.s.messages[md.GetOutputType()],
				readOnly:   md.GetOptions().GetIdempotencyLevel() == descriptorpb.MethodOptions_NO_SIDE_EFFECTS,
				deprecated: md.GetOptions().GetDeprecated(),
			}
			if m.request == nil || m.response == nil || md.GetClientStreaming() || md.GetServerStreaming() {
				return fmt.Errorf("method %s.%s needs unary messages", svc.name, m.name)
			}
			svc.methods = append(svc.methods, m)
		}
		switch svc.name {
		case "Host":
			r.s.host = svc
		case "Mod":
			r.s.mod = svc
		}
	}

	// Refuse a file that lacks a part of the boundary.
	if r.s.host == nil || r.s.mod == nil {
		return fmt.Errorf("%s must declare the Host and Mod services", r.source.GetName())
	}
	if r.s.messages["."+r.source.GetPackage()+".Empty"] == nil {
		return fmt.Errorf("%s must declare Empty", r.source.GetName())
	}
	return nil
}

// realOneofs drops the synthetic oneofs that proto3 optional fields carry.
func realOneofs(oneofs []*oneof) []*oneof {
	var real []*oneof
	for _, o := range oneofs {
		if len(o.fields) != 0 {
			real = append(real, o)
		}
	}
	return real
}

// comments returns the leading comment of each element of f by its source
// path, such as "4.2" for the third message.
func comments(f *descriptorpb.FileDescriptorProto) map[string]string {
	docs := map[string]string{}
	for _, location := range f.GetSourceCodeInfo().GetLocation() {
		text := location.GetLeadingComments()
		if text == "" {
			continue
		}
		parts := make([]string, len(location.GetPath()))
		for i, step := range location.GetPath() {
			parts[i] = fmt.Sprint(step)
		}
		lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
		for i, line := range lines {
			lines[i] = strings.TrimRight(strings.TrimPrefix(line, " "), " ")
		}
		docs[strings.Join(parts, ".")] = strings.Join(lines, "\n")
	}
	return docs
}
