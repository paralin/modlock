package main

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"unicode"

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
	// file is the file that declares the services, Call and Reply.
	file *protoFile
}

// protoFile is one schema file, which each generated library imports for the
// messages and enums it declares.
type protoFile struct {
	// path is the file's path in the repository, such as
	// src/wasm/players/players.proto.
	path string
	// pkg is its protobuf package, such as modlock.wasm.players.
	pkg string
	// goPath and goName are the Go package's import path and name.
	goPath, goName string
}

// message is one protobuf message.
type message struct {
	// name is the message's name in the mod libraries, nested names joined
	// by underscores as the generated code joins them, such as Pawn_Hero.
	name   string
	full   string
	file   *protoFile
	doc    string
	fields []*field
	oneofs []*oneof
	// mapEntry marks the entry message of a map field, which holds its key
	// and value.
	mapEntry bool
}

// field is one field of a message.
type field struct {
	// name is the field's name in the schema, such as max_health.
	name     string
	number   int32
	doc      string
	kind     descriptorpb.FieldDescriptorProto_Type
	repeated bool
	// optional is true for a field marked optional.
	optional bool
	// oneof is the oneof holding the field, or nil.
	oneof *oneof
	// message and enum are the field's type when it has one.
	message *message
	enum    *enum
	// hero marks a string field that names a hero by the game's name, such
	// as hero_nano. The libraries take any name heroNamed accepts there, such
	// as Calico, and send the game's name.
	hero bool
	// class is the class a call's result holds although its field's name does
	// not say so, as classes lists by method.
	class *class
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

// oneof is one oneof of a message, which a field outside the oneof never
// shares.
type oneof struct {
	name   string
	doc    string
	fields []*field
	// keyed marks the oneof of a union two of whose cases share a
	// JavaScript typeof, such as an int32 and a float. TypeScript, Luau and
	// Python cannot tell those cases apart by value, so a mod passes a record
	// holding one case by its name; Go still takes any of its cases' types.
	keyed bool
}

// enum is one protobuf enum.
type enum struct {
	name   string
	full   string
	file   *protoFile
	doc    string
	values []*enumValue
}

// enumValue is one value of an enum.
type enumValue struct {
	// name is the value's name in the schema, such as SCREEN_EFFECT_BLACK.
	name   string
	number int32
	doc    string
}

// service is one service of the schema.
type service struct {
	name    string
	doc     string
	methods []*method
}

// method is one method of a service.
type method struct {
	name     string
	doc      string
	request  *message
	response *message
	// readOnly is set for a method marked NO_SIDE_EFFECTS, which changes
	// nothing in the game, so a reader may keep what it read before it.
	readOnly bool
	// deprecated is set for a method the host still answers for published
	// mods, which the libraries no longer call.
	deprecated bool
}

// readSchema builds the schema from a compiled descriptor set that includes
// source info, taking the services from the file named file.
func readSchema(set *descriptorpb.FileDescriptorSet, file string) (*schema, error) {
	// Index declarations and defer field references until every file is read.
	s := &schema{messages: map[string]*message{}, enums: map[string]*enum{}}
	type pending struct {
		field    *field
		typeName string
	}
	var types []pending
	var services []*descriptorpb.ServiceDescriptorProto
	var serviceDocs map[string]string
	var serviceFile *descriptorpb.FileDescriptorProto
	for _, f := range set.GetFile() {
		docs := comments(f)
		prefix := "." + f.GetPackage() + "."
		goPath, goName, _ := strings.Cut(f.GetOptions().GetGoPackage(), ";")
		pf := &protoFile{
			path:   strings.TrimPrefix(f.GetName(), modulePath+"/"),
			pkg:    f.GetPackage(),
			goPath: goPath,
			goName: goName,
		}
		var addEnum func(e *descriptorpb.EnumDescriptorProto, name, full, path string)
		addEnum = func(e *descriptorpb.EnumDescriptorProto, name, full, path string) {
			en := &enum{name: name, full: full, file: pf, doc: docs[path]}
			for j, v := range e.GetValue() {
				en.values = append(en.values, &enumValue{name: v.GetName(), number: v.GetNumber(), doc: docs[fmt.Sprint(path, ".2.", j)]})
			}
			s.enums[en.full] = en
			s.enumOrder = append(s.enumOrder, en)
		}
		var addMessage func(m *descriptorpb.DescriptorProto, name, full, path string)
		addMessage = func(m *descriptorpb.DescriptorProto, name, full, path string) {
			// Decode one message and its declared oneofs and fields.
			msg := &message{name: name, full: full, file: pf, doc: docs[path], mapEntry: m.GetOptions().GetMapEntry()}
			for j, o := range m.GetOneofDecl() {
				msg.oneofs = append(msg.oneofs, &oneof{name: o.GetName(), doc: docs[fmt.Sprint(path, ".8.", j)]})
			}
			for j, fd := range m.GetField() {
				fl := &field{
					name:     fd.GetName(),
					number:   fd.GetNumber(),
					doc:      docs[fmt.Sprint(path, ".2.", j)],
					kind:     fd.GetType(),
					repeated: fd.GetLabel() == descriptorpb.FieldDescriptorProto_LABEL_REPEATED,
					optional: fd.GetProto3Optional(),
				}
				if fd.OneofIndex != nil && !fl.optional {
					fl.oneof = msg.oneofs[fd.GetOneofIndex()]
					fl.oneof.fields = append(fl.oneof.fields, fl)
				}
				if fd.GetTypeName() != "" {
					types = append(types, pending{fl, fd.GetTypeName()})
				}
				msg.fields = append(msg.fields, fl)
			}

			// Classify real unions before indexing nested declarations.
			msg.oneofs = realOneofs(msg.oneofs)
			if msg.isUnion() {
				msg.oneofs[0].keyed = msg.oneofs[0].sharesTypeOf()
			}
			s.messages[msg.full] = msg
			s.messageOrder = append(s.messageOrder, msg)
			for j, nested := range m.GetNestedType() {
				addMessage(nested, name+"_"+nested.GetName(), full+"."+nested.GetName(), fmt.Sprint(path, ".3.", j))
			}
			for j, nested := range m.GetEnumType() {
				addEnum(nested, name+"_"+nested.GetName(), full+"."+nested.GetName(), fmt.Sprint(path, ".4.", j))
			}
		}
		for i, m := range f.GetMessageType() {
			addMessage(m, m.GetName(), prefix+m.GetName(), fmt.Sprint(4, ".", i))
		}
		for i, e := range f.GetEnumType() {
			addEnum(e, e.GetName(), prefix+e.GetName(), fmt.Sprint(5, ".", i))
		}
		if f.GetName() == file {
			services, serviceDocs, serviceFile, s.file = f.GetService(), docs, f, pf
		}
	}
	if serviceFile == nil {
		return nil, fmt.Errorf("the descriptor set lacks %s", file)
	}

	// The mod libraries name every type by its short name alone, so no two
	// packages may declare the same one.
	declared := map[string]string{}
	for _, m := range s.messageOrder {
		if other, ok := declared[m.name]; ok {
			return nil, fmt.Errorf("%s and %s share the name %s", other, m.full, m.name)
		}
		declared[m.name] = m.full
	}
	for _, e := range s.enumOrder {
		if other, ok := declared[e.name]; ok {
			return nil, fmt.Errorf("%s and %s share the name %s", other, e.full, e.name)
		}
		declared[e.name] = e.full
	}

	// Resolve each field's message or enum type.
	for _, p := range types {
		p.field.message, p.field.enum = s.messages[p.typeName], s.enums[p.typeName]
		if p.field.message == nil && p.field.enum == nil {
			return nil, fmt.Errorf("field %s has unknown type %s", p.field.name, p.typeName)
		}
	}

	// Mark the fields that name a hero.
	for _, name := range heroFields {
		dot := strings.LastIndex(name, ".")
		m := s.messages[name[:dot]]
		if m == nil {
			return nil, fmt.Errorf("hero field %s: no such message", name)
		}
		i := slices.IndexFunc(m.fields, func(f *field) bool { return f.name == name[dot+1:] })
		if i < 0 || m.fields[i].kind != descriptorpb.FieldDescriptorProto_TYPE_STRING {
			return nil, fmt.Errorf("hero field %s: no such string field", name)
		}
		m.fields[i].hero = true
	}

	// Find the messages of the services outside Modlock.
	for _, name := range serviceMessages {
		m := s.messages[name]
		if m == nil {
			return nil, fmt.Errorf("service message %s: no such message", name)
		}
		s.services = append(s.services, m)
	}

	// Read the services.
	prefix := "." + serviceFile.GetPackage() + "."
	for i, sd := range services {
		svc := &service{name: sd.GetName(), doc: serviceDocs[fmt.Sprint(6, ".", i)]}
		for j, md := range sd.GetMethod() {
			m := &method{
				name:       md.GetName(),
				doc:        serviceDocs[fmt.Sprint(6, ".", i, ".2.", j)],
				request:    s.messages[md.GetInputType()],
				response:   s.messages[md.GetOutputType()],
				readOnly:   md.GetOptions().GetIdempotencyLevel() == descriptorpb.MethodOptions_NO_SIDE_EFFECTS,
				deprecated: md.GetOptions().GetDeprecated(),
			}
			if m.request == nil || m.response == nil || md.GetClientStreaming() || md.GetServerStreaming() {
				return nil, fmt.Errorf("method %s.%s needs unary messages", svc.name, m.name)
			}
			svc.methods = append(svc.methods, m)
		}
		switch svc.name {
		case "Host":
			s.host = svc
		case "Mod":
			s.mod = svc
		}
	}
	if s.host == nil || s.mod == nil {
		return nil, fmt.Errorf("%s must declare the Host and Mod services", file)
	}
	if s.messages[prefix+"Empty"] == nil {
		return nil, fmt.Errorf("%s must declare Empty", file)
	}
	return s, nil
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

// isMap reports whether f is a map field of a service outside Modlock, which
// the Luau and Python libraries hold as a table or dict. Other map fields,
// such as an interface node's variables, travel as the list of entries the
// interface modules build.
func (f *field) isMap() bool {
	return f.repeated && f.message != nil && f.message.mapEntry && f.message.file.isService()
}

// isService reports whether p declares the messages of a service outside
// Modlock.
func (p *protoFile) isService() bool {
	return slices.Contains(serviceFiles, modulePath+"/"+p.path)
}

// isEmpty reports whether m has no fields.
func (m *message) isEmpty() bool {
	return len(m.fields) == 0
}

// isUnion reports whether m holds only one oneof, which each language
// represents as a union of its cases' types.
func (m *message) isUnion() bool {
	return len(m.oneofs) == 1 && len(m.oneofs[0].fields) == len(m.fields)
}

// isBareUnion reports whether m is a union a mod passes as its case's bare
// value.
func (m *message) isBareUnion() bool {
	return m.isUnion() && !m.oneofs[0].keyed
}

// sharesTypeOf reports whether two of o's cases share a JavaScript typeof.
func (o *oneof) sharesTypeOf() bool {
	seen := map[string]bool{}
	for _, f := range o.fields {
		kind := typeOf(f)
		if seen[kind] {
			return true
		}
		seen[kind] = true
	}
	return false
}

// class is a kind of thing a mod addresses by a number the host gives it.
// A request whose first field is the class's field calls a method of the
// class.
type class struct {
	// name is the class's name in every language.
	name string
	doc  string
	// parent is the class this one extends, or nil. A class with a parent
	// holds the parent's number and has every method of the parent.
	parent *class
	// field is the field name that holds the class's number, or empty for a
	// class whose calls and results are listed by method instead.
	field string
	// calls are the methods that belong to the class though their first
	// field's name does not say so.
	calls []string
	// makes are the methods whose result is a value of the class though its
	// field's name does not say so.
	makes []string
	// key is the member that holds the number, in lowerCamel form, and
	// goKey and goType are its Go name and type.
	key    string
	keyDoc string
	goKey  string
	goType string
	// alias is a deprecated name of the key, in lowerCamel form, and goAlias
	// its Go name, or empty.
	alias   string
	goAlias string
	// noun is the word a method name drops, such as Object in MoveObject.
	noun string
	// also are other field names that hold the class, such as the two players
	// of a kill.
	also []string
	// interned gives each connection that holds the number its own value, so
	// == tells whether two values are the same thing and a value that comes
	// back for a new holder never finds the old one's entry in a table.
	// Languages that compare objects by identity keep one object per holder
	// and release it when the holder changes; Go's value carries a count of
	// the holders, kept by hand beside the library's player list.
	interned bool
	// scenery marks a class whose values are never a player's hero, so moving
	// or removing one leaves every Pawn the mod read in the event as it was.
	scenery bool
}

// entityClass is the class of any entity, which every kind of thing a mod
// places in the world extends. Many other calls take an entity's handle as a
// number, so its calls and results are listed by method.
var entityClass = &class{
	name:   "Entity",
	doc:    "Entity is one entity in the world, by its entity handle. Any live entity\ncan be moved and pushed; the mod hides, shows and removes only its own.",
	key:    "entity",
	goKey:  "Handle",
	goType: "uint32",
	keyDoc: "entity is the entity's handle, as traces and damage events report it.",
	noun:   "Entity",
	calls:  []string{"MoveEntity", "PushEntity", "RemoveEntity", "SetEntityHidden", "ShowEntityOnlyTo", "ShowEntityToAll"},
	makes:  []string{"CreateEntity"},
}

// classes are the classes of the mod libraries, each after its parent.
var classes = []*class{
	{
		name:     "Player",
		doc:      "Player addresses one connected player by their server slot.",
		field:    "player",
		key:      "slot",
		goKey:    "Slot",
		goType:   "int32",
		keyDoc:   "slot identifies the player on the server.",
		noun:     "Player",
		also:     []string{"victim_player", "attacker_player", "target_player", "healer_player"},
		interned: true,
	},
	entityClass,
	{
		name:    "WorldObject",
		doc:     "WorldObject is one model, text, particle effect or fog box the mod placed\nin the world.",
		parent:  entityClass,
		field:   "object",
		alias:   "id",
		goAlias: "ID",
		noun:    "Object",
		scenery: true,
	},
	{
		name:   "Npc",
		doc:    "Npc is one unit the mod spawned.",
		parent: entityClass,
		field:  "npc",
		noun:   "Npc",
	},
	{
		name:   "Pickup",
		doc:    "Pickup is one pickup the mod placed.",
		parent: entityClass,
		field:  "pickup",
		noun:   "Pickup",
	},
}

// keyed returns the class that declares the number c holds: its parent, or c
// itself.
func (c *class) keyed() *class {
	if c.parent != nil {
		return c.parent
	}
	return c
}

// extended reports whether another class extends c.
func (c *class) extended() bool {
	return slices.ContainsFunc(classes, func(other *class) bool { return other.parent == c })
}

// classOf returns the class a field holds, or nil.
func classOf(f *field) *class {
	if f.class != nil {
		return f.class
	}
	if f.message != nil || f.enum != nil || f.repeated {
		return nil
	}
	for _, c := range classes {
		if c.field == f.name || slices.Contains(c.also, f.name) {
			return c
		}
	}
	return nil
}

// receiverOf returns the class m is a method of, or nil for a free function.
func receiverOf(m *method) *class {
	if len(m.request.fields) == 0 {
		return nil
	}
	for _, c := range classes {
		if slices.Contains(c.calls, m.name) {
			return c
		}
	}
	return classOf(m.request.fields[0])
}

// resultOf returns f, the field holding m's result, marked with the class
// that lists m as making its values.
func resultOf(m *method, f *field) *field {
	for _, c := range classes {
		if slices.Contains(c.makes, m.name) {
			made := *f
			made.class = c
			return &made
		}
	}
	return f
}

// skipped are Host methods the libraries call by hand instead of through a
// generated function: Ui takes the interface tree each library builds, and
// Players answers from the roster PlayersChanged keeps.
var skipped = map[string]bool{"Ui": true, "Players": true}

// call is one Host method as the libraries present it.
type call struct {
	method *method
	// receiver is the request field that makes the call a method of its
	// class, or nil for a free function.
	receiver *field
	class    *class
	// name is the call's name in lowerCamel form.
	name string
	// options is true when the request is one options argument.
	options bool
	// params are the positional arguments, without the receiver.
	params []*param
	// result is the response field the call returns, or nil when it returns
	// whether it succeeded. A union response returns itself, through a
	// result field without a name whose message is the response.
	result *field
}

// returnsResponse reports whether c returns its whole response, a union,
// rather than one field of it.
func (c *call) returnsResponse() bool {
	return c.result != nil && c.result.name == ""
}

// param is one positional argument: a field, or a oneof standing for its
// fields.
type param struct {
	name     string
	field    *field
	oneof    *oneof
	optional bool
}

// calls returns the Host methods the libraries generate, in schema order. A
// deprecated method stays with the host alone.
func (s *schema) calls() ([]*call, error) {
	var calls []*call
	for _, m := range s.host.methods {
		if skipped[m.name] || m.deprecated {
			continue
		}
		c := &call{method: m, name: lowerCamel(m.name)}
		fields := m.request.fields
		if class := receiverOf(m); class != nil {
			c.receiver, c.class = fields[0], class
			c.name = lowerCamel(strings.Replace(m.name, class.noun, "", 1))
			fields = fields[1:]
		}
		if strings.HasSuffix(m.request.name, "Options") {
			c.options = true
		} else {
			seen := map[*oneof]bool{}
			for _, f := range fields {
				switch {
				case f.oneof == nil:
					c.params = append(c.params, &param{name: lowerCamel(f.name), field: f, optional: f.optional || f.repeated})
				case !seen[f.oneof]:
					seen[f.oneof] = true
					c.params = append(c.params, &param{name: lowerCamel(f.oneof.name), oneof: f.oneof})
				}
			}
			for i := 1; i < len(c.params); i++ {
				if c.params[i-1].optional && !c.params[i].optional {
					return nil, fmt.Errorf("%s: optional %s precedes required %s", m.name, c.params[i-1].name, c.params[i].name)
				}
			}
		}
		switch {
		case m.response.isUnion():
			c.result = &field{kind: descriptorpb.FieldDescriptorProto_TYPE_MESSAGE, message: m.response}
		case len(m.response.fields) == 0:
		case len(m.response.fields) == 1:
			c.result = resultOf(m, m.response.fields[0])
		default:
			return nil, fmt.Errorf("%s: a response holds at most one field or one oneof", m.name)
		}
		calls = append(calls, c)
	}
	return calls, nil
}

// camel returns a schema name in UpperCamel form: max_health becomes
// MaxHealth.
func camel(name string) string {
	var b strings.Builder
	upper := true
	for _, r := range name {
		switch {
		case r == '_':
			upper = true
		case upper:
			b.WriteRune(unicode.ToUpper(r))
			upper = false
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// lowerCamel returns a schema or method name in lowerCamel form: max_health
// and MaxHealth become maxHealth.
func lowerCamel(name string) string {
	name = camel(name)
	if name == "" {
		return ""
	}
	return strings.ToLower(name[:1]) + name[1:]
}

// valueName returns an enum value's name without its enum's prefix, in
// lowerCamel form: SCREEN_EFFECT_MATCH_INTRO becomes matchIntro.
func (e *enum) valueName(v *enumValue) string {
	short := strings.TrimPrefix(v.name, upperSnake(e.name)+"_")
	return lowerCamel(strings.ToLower(short))
}

// upperSnake returns an UpperCamel name in UPPER_SNAKE form.
func upperSnake(name string) string {
	var b strings.Builder
	for i, r := range name {
		if i != 0 && unicode.IsUpper(r) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToUpper(r))
	}
	return b.String()
}

// named returns values whose names a mod uses: every value but the unset
// *_UNKNOWN.
func (e *enum) named() []*enumValue {
	var values []*enumValue
	for _, v := range e.values {
		if !strings.HasSuffix(v.name, "_UNKNOWN") {
			values = append(values, v)
		}
	}
	return values
}

// rename replaces the leading word of doc, the schema's name for what it
// describes, with the name a language gives it.
func rename(doc, from, to string) string {
	if rest, ok := strings.CutPrefix(doc, from); ok && (rest == "" || rest[0] == ' ') {
		return to + rest
	}
	return doc
}

// reach collects the messages and enums a set of root messages reaches
// through their fields, in first-reached order.
type reach struct {
	messages []*message
	enums    []*enum
	seen     map[any]bool
}

// add adds m and everything it reaches.
func (r *reach) add(m *message) {
	// Track the first encounter before descending into message fields.
	if r.seen == nil {
		r.seen = map[any]bool{}
	}
	if r.seen[m] {
		return
	}
	r.seen[m] = true
	r.messages = append(r.messages, m)
	for _, f := range m.fields {
		r.addField(f)
	}
}

// addField adds the type of f and everything it reaches.
func (r *reach) addField(f *field) {
	switch {
	case f.message != nil:
		r.add(f.message)
	case f.enum != nil && !r.seen[f.enum]:
		r.seen[f.enum] = true
		r.enums = append(r.enums, f.enum)
	}
}

// include merges a reached graph while retaining the first encounter of each type.
func (r *reach) include(other *reach) {
	for _, m := range other.messages {
		r.add(m)
	}
}

// markAbsent preserves protobuf presence for singular service-message fields.
func (r *reach) markAbsent(absent map[*field]bool) {
	for _, m := range r.messages {
		for _, f := range m.fields {
			if f.message != nil && !f.repeated {
				absent[f] = true
			}
		}
	}
}

// directions holds the messages and enums a mod writes and reads, which the
// libraries write types for.
type directions struct {
	// inputs and outputs are the messages a mod writes and reads.
	inputs, outputs map[*message]bool
	// omitted holds the receiver field an options message leaves out.
	omitted map[*message]*field
	// enumsIn and enumsOut are the enums a mod writes and reads.
	enumsIn, enumsOut map[*enum]bool
}

// directions finds the messages and enums each direction of calls and the
// Mod service carries.
func (s *schema) directions(calls []*call) *directions {
	// Resolve public call arguments and results before processing Mod events.
	d := &directions{omitted: map[*message]*field{}}
	var in, out reach
	for _, c := range calls {
		if c.options {
			in.add(c.method.request)
			if c.receiver != nil {
				d.omitted[c.method.request] = c.receiver
			}
		}
		for _, p := range c.params {
			for _, f := range p.fields() {
				in.addField(f)
			}
		}
		if c.result != nil {
			out.addField(c.result)
		}
	}
	for _, m := range s.mod.methods {
		if !m.request.isEmpty() {
			out.add(m.request)
		}
		if !m.response.isEmpty() {
			in.add(m.response)
		}
	}
	d.inputs, d.outputs = set(in.messages), set(out.messages)
	d.enumsIn, d.enumsOut = set(in.enums), set(out.enums)
	return d
}

// fields returns the fields a parameter stands for.
func (p *param) fields() []*field {
	if p.oneof != nil {
		return p.oneof.fields
	}
	return []*field{p.field}
}

// set returns the members of items as a set.
func set[T comparable](items []T) map[T]bool {
	s := map[T]bool{}
	for _, item := range items {
		s[item] = true
	}
	return s
}

// writeComment writes each line of text at indent behind the language's line
// comment marker.
func writeComment(out *bytes.Buffer, indent, marker, text string) {
	// An empty text writes nothing.
	if text == "" {
		return
	}

	// Mark each line, keeping blank lines free of trailing spaces.
	for line := range strings.SplitSeq(text, "\n") {
		if line == "" {
			fmt.Fprintf(out, "%s%s\n", indent, marker)
			continue
		}
		fmt.Fprintf(out, "%s%s %s\n", indent, marker, line)
	}
}
