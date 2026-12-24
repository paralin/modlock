package main

import (
	"slices"
	"strings"

	"github.com/aperturerobotics/protobuf-go-lite/types/descriptorpb"
)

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
	// typeName is the full name of the field's message or enum, or empty for a
	// scalar.
	typeName string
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
		kind := f.typeOf()
		if seen[kind] {
			return true
		}
		seen[kind] = true
	}
	return false
}

// valueName returns an enum value's name without its enum's prefix, in
// lowerCamel form: SCREEN_EFFECT_MATCH_INTRO becomes matchIntro.
func (e *enum) valueName(v *enumValue) string {
	short := strings.TrimPrefix(v.name, upperSnake(e.name)+"_")
	return lowerCamel(strings.ToLower(short))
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

// typeOf returns what JavaScript's typeof answers for a value of f.
func (f *field) typeOf() string {
	switch f.kind {
	case descriptorpb.FieldDescriptorProto_TYPE_BOOL:
		return "boolean"
	case descriptorpb.FieldDescriptorProto_TYPE_STRING:
		return "string"
	case descriptorpb.FieldDescriptorProto_TYPE_MESSAGE, descriptorpb.FieldDescriptorProto_TYPE_BYTES:
		return "object"
	}
	if f.is64() {
		return "bigint"
	}
	return "number"
}

// is64 reports whether f holds a 64-bit integer.
func (f *field) is64() bool {
	switch f.kind {
	case descriptorpb.FieldDescriptorProto_TYPE_INT64, descriptorpb.FieldDescriptorProto_TYPE_UINT64,
		descriptorpb.FieldDescriptorProto_TYPE_SINT64, descriptorpb.FieldDescriptorProto_TYPE_FIXED64,
		descriptorpb.FieldDescriptorProto_TYPE_SFIXED64:
		return true
	}
	return false
}

// mapped returns the name of the library type a message maps to, or empty
// for a message the generator writes.
func mapped(m *message) string {
	switch m.full {
	case ".modlock.geometry.Vec3":
		return "Vector"
	case ".modlock.geometry.EulerAngles":
		return "Angles"
	}
	return ""
}

// declared returns the name a library declares for the type of f's value: its
// class, its message or its enum. It returns "" for a scalar.
func (f *field) declared() string {
	switch c := f.holds(); {
	case c != nil:
		return c.name
	case f.message != nil:
		if name := mapped(f.message); name != "" {
			return name
		}
		return f.message.name
	case f.enum != nil:
		return f.enum.name
	}
	return ""
}
