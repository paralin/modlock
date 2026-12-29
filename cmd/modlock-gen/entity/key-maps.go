package entity

import (
	"slices"

	"github.com/paralin/modlock/src/host_app/dump"
)

// keyValues maps each key type a library can set to its value. A key of
// another type, an array or an entity handle, has no typed option.
var keyValues = map[dump.KeyType]value{
	dump.KeyType_KEY_TYPE_BOOLEAN:                     "boolean",
	dump.KeyType_KEY_TYPE_INT16:                       "integer",
	dump.KeyType_KEY_TYPE_INT32:                       "integer",
	dump.KeyType_KEY_TYPE_UINT8:                       "integer",
	dump.KeyType_KEY_TYPE_UINT16:                      "integer",
	dump.KeyType_KEY_TYPE_UINT32:                      "integer",
	dump.KeyType_KEY_TYPE_TICK:                        "integer",
	dump.KeyType_KEY_TYPE_FLOAT32:                     "number",
	dump.KeyType_KEY_TYPE_TIME:                        "number",
	dump.KeyType_KEY_TYPE_STRING:                      "text",
	dump.KeyType_KEY_TYPE_UTLSTRING:                   "text",
	dump.KeyType_KEY_TYPE_UTLSTRINGTOKEN:              "text",
	dump.KeyType_KEY_TYPE_GLOBALSYMBOL:                "text",
	dump.KeyType_KEY_TYPE_SOUNDNAME:                   "text",
	dump.KeyType_KEY_TYPE_HMATERIAL:                   "text",
	dump.KeyType_KEY_TYPE_HMODEL:                      "text",
	dump.KeyType_KEY_TYPE_HRENDERTEXTURE:              "text",
	dump.KeyType_KEY_TYPE_HPARTICLESYSTEMDEFINITION:   "text",
	dump.KeyType_KEY_TYPE_HPOSTPROCESSING:             "text",
	dump.KeyType_KEY_TYPE_VECTOR:                      "vector",
	dump.KeyType_KEY_TYPE_POSITION_VECTOR:             "vector",
	dump.KeyType_KEY_TYPE_DIRECTION_VECTOR_WORLDSPACE: "vector",
	dump.KeyType_KEY_TYPE_NETWORK_QUANTIZED_VECTOR:    "vector",
	dump.KeyType_KEY_TYPE_COLOR32:                     "color",
	dump.KeyType_KEY_TYPE_QANGLE:                      "angles",
	dump.KeyType_KEY_TYPE_QANGLE_WORLDSPACE:           "angles",
}

// key is one spawn key value a library sets through a typed option.
type key struct {
	// name is the key, such as rendercolor.
	name string
	// value is how the key's value travels.
	value value
}

// keyMap is one data description: the key values it adds to its base's.
type keyMap struct {
	// name is the data description's class name, such as CBaseModelEntity.
	name string
	// base is the base data description, or nil.
	base *keyMap
	// keys are the keys the map adds, embedded maps' included, leaving out a
	// name a base already has.
	keys []key
}

// all returns every key of the map and its bases, the map's own first.
func (m *keyMap) all() []key {
	var keys []key
	for ; m != nil; m = m.base {
		keys = append(keys, m.keys...)
	}
	return keys
}

// has reports whether the map or a base has the key name.
func (m *keyMap) has(name string) bool {
	return slices.ContainsFunc(m.all(), func(k key) bool { return k.name == name })
}

// keyMaps resolves a dump's data descriptions to the keys they add.
type keyMaps struct {
	// s is the schema, whose classes name the components they hold.
	s *schema
	// dumped holds each data description by its name.
	dumped map[string]*dump.DataMap
	// resolved holds each key map by its name.
	resolved map[string]*keyMap
	// order lists the key maps, each after its base.
	order []*keyMap
}

// resolve returns the key map of the data description name, or nil for the
// empty name a root's base has. It resolves each once, after its base.
func (r *keyMaps) resolve(name string) *keyMap {
	// Reuse a map another designer or description resolved.
	if m, ok := r.resolved[name]; ok || name == "" {
		return m
	}
	dm := r.dumped[name]
	m := &keyMap{name: name, base: r.resolve(dm.GetBase())}
	r.resolved[name] = m
	r.order = append(r.order, m)

	// Gather its own keys, then those of the components its class holds.
	r.gather(m, dm, false)
	for _, component := range r.s.components(name) {
		r.gather(m, r.dumped[component], true)
	}
	return m
}

// gather adds to m the keys of dm and of the maps embedded in it, an embedded
// map's with its bases', and with bases those of dm's bases too.
func (r *keyMaps) gather(m *keyMap, dm *dump.DataMap, bases bool) {
	for ; dm != nil; dm = r.dumped[dm.GetBase()] {
		for _, kv := range dm.GetKeyValues() {
			v, ok := keyValues[kv.GetType()]
			if ok && kv.GetCount() == 1 && identifier.MatchString(kv.GetName()) && !m.has(kv.GetName()) {
				m.keys = append(m.keys, key{name: kv.GetName(), value: v})
			}
		}
		for _, embedded := range dm.GetEmbedded() {
			r.gather(m, r.dumped[embedded.GetDataMap()], true)
		}
		if !bases {
			return
		}
	}
}
