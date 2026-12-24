package entity

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/paralin/modlock/src/host_app/dump"
	"github.com/pkg/errors"
)

const (
	// serverModule is the schema module that holds the server's entity classes.
	serverModule = "server"
	// entityRoot is the class every entity derives from.
	entityRoot = "CEntityInstance"
	// componentRoot is the class every entity component derives from.
	componentRoot = "CEntityComponent"
	// rulesRoot is the class every game rules class derives from.
	rulesRoot = "CGameRules"
)

// handleType matches a typed entity handle.
var handleType = regexp.MustCompile(`^CHandle< (\w+) >$`)

// listType matches a game list: a CUtlVector or a networked one, which share a
// layout.
var listType = regexp.MustCompile(`^(?:CUtlVector|CNetworkUtlVectorBase)< (.+) >$`)

// scalars maps each schema scalar type to its wire field type.
var scalars = map[string]string{
	"bool": "bool", "int8": "int8", "int16": "int16", "int32": "int32", "int64": "int64",
	"uint8": "uint8", "uint16": "uint16", "uint32": "uint32", "uint64": "uint64", "float32": "float32", "float64": "float64",
	"Vector": "vector", "VectorWS": "vector", "CEntityHandle": "handle", "CUtlString": "string", "CUtlSymbolLarge": "string",
}

// enumTypes maps an enum's storage size to its underlying integer type.
var enumTypes = map[uint32]string{1: "uint8", 2: "uint16", 4: "uint32", 8: "uint64"}

// schema is every class and enum of one game dump.
type schema struct {
	// classes holds each class by name, the server module's when several modules
	// declare one name.
	classes map[string]*dump.SchemaClass
	// enums maps each enum name to its underlying integer type.
	enums map[string]string
}

// readSchema reads schemas.json from a game dump directory.
func readSchema(dir string) (*schema, error) {
	// Decode the dump.
	var dumped dump.Schemas
	if err := readDump(dir, "schemas.json", &dumped); err != nil {
		return nil, err
	}

	// Index the enums and classes.
	s := &schema{classes: map[string]*dump.SchemaClass{}, enums: map[string]string{}}
	for _, e := range dumped.GetEnums() {
		s.enums[e.GetName()] = enumTypes[e.GetSize()]
	}
	for _, c := range dumped.GetClasses() {
		if s.classes[c.GetName()].GetModule() != serverModule {
			s.classes[c.GetName()] = c
		}
	}
	return s, nil
}

// readDump decodes the file name of a game dump directory into message.
func readDump(dir, name string, message interface{ UnmarshalJSON([]byte) error }) error {
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	return errors.Wrap(message.UnmarshalJSON(data), "decode "+name)
}

// base returns the class the class named name derives from, or empty. The game
// rules are not an entity, but the host reads their fields through the rules
// proxy entity, so their classes take the entity root as a base and wrap the
// proxy's handle.
func (s *schema) base(name string) string {
	if name == rulesRoot {
		return entityRoot
	}
	if bases := s.classes[name].GetBases(); len(bases) != 0 {
		return bases[0].GetName()
	}
	return ""
}

// derives reports whether the class named name is root or derives from it
// through classes the schema holds.
func (s *schema) derives(name, root string) bool {
	for name != "" && name != root {
		name = s.base(name)
	}
	return name == root
}

// components returns the classes of the components the class named name
// declares, held inline or by pointer, such as the body component of
// CBaseEntity, whose scene node takes an entity's origin and scale.
func (s *schema) components(name string) []string {
	var components []string
	for _, f := range s.classes[name].GetFields() {
		if typ := strings.TrimSuffix(f.GetType(), "*"); s.derives(typ, componentRoot) {
			components = append(components, typ)
		}
	}
	return components
}

// entityClasses returns the entity root and every server entity class, each
// after its base, with siblings in name order.
func (s *schema) entityClasses() []*Class {
	// Group the server's entity classes, and the bases they derive through,
	// under their bases.
	children := map[string][]string{}
	grouped := map[string]bool{entityRoot: true}
	for name, c := range s.classes {
		if c.GetModule() != serverModule || !s.derives(name, entityRoot) {
			continue
		}
		for ; !grouped[name]; name = s.base(name) {
			grouped[name] = true
			children[s.base(name)] = append(children[s.base(name)], name)
		}
	}

	// Walk the hierarchy from the root. A base from another module holds no
	// server fields, so it appears without them.
	var ordered []*Class
	var walk func(name string)
	walk = func(name string) {
		// Add the class.
		c := &Class{Name: name, Base: s.base(name)}
		if s.classes[name].GetModule() == serverModule {
			c.Fields = s.fields(name)
		}
		ordered = append(ordered, c)

		// Add its children after it.
		slices.Sort(children[name])
		for _, child := range children[name] {
			walk(child)
		}
	}
	walk(entityRoot)
	return ordered
}

// fields returns the fields of the class named name the host can read.
func (s *schema) fields(name string) []*Field {
	var fields []*Field
	for _, declared := range s.classes[name].GetFields() {
		if f, ok := s.resolve(declared.GetType()); ok {
			f.Name = declared.GetName()
			fields = append(fields, &f)
		}
	}
	return fields
}

// resolve returns how the host reads a field of the declared type typ, and
// reports false for a type the host cannot read, such as a map.
func (s *schema) resolve(typ string) (Field, bool) {
	// A scalar, angle or handle reads directly.
	if wire, ok := scalars[typ]; ok {
		return Field{Wire: wire}, true
	}
	if typ == "QAngle" {
		return Field{Wire: "vector", Angles: true}, true
	}
	if m := handleType.FindStringSubmatch(typ); m != nil {
		f := Field{Wire: "handle"}
		if s.derives(m[1], entityRoot) {
			f.Target = m[1]
		}
		return f, true
	}

	// A list reads as its elements, when the host can read one.
	if m := listType.FindStringSubmatch(typ); m != nil {
		element, ok := s.resolve(m[1])
		return Field{Wire: element.Wire, List: true}, ok && !element.List
	}

	// An enum reads as the unsigned integer of its size.
	if wire, ok := s.enums[typ]; ok {
		return Field{Wire: wire}, wire != ""
	}

	// A boxed class, such as GameTime_t, reads as the scalar it wraps.
	c := s.classes[typ]
	boxed := slices.ContainsFunc(c.GetMetadata(), func(m string) bool { return strings.HasPrefix(m, "MIsBoxed") })
	if boxed && len(c.GetFields()) == 1 {
		return s.resolve(c.GetFields()[0].GetType())
	}
	return Field{}, false
}
