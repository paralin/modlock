package entity

import "github.com/paralin/modlock/src/host_app/dump"

// keyMapReader resolves the data descriptions of a game dump.
type keyMapReader struct {
	// schema gives the components each class holds.
	schema *schema
	// dumped holds each data description by name.
	dumped map[string]*dump.DataMap
	// resolved holds each resolved map by name.
	resolved map[string]*KeyMap
	// ordered lists the resolved maps, each after its base.
	ordered []*KeyMap
}

// resolve returns the map named name, or nil for an empty name. It holds the
// keys of its embedded maps and of the components its schema class holds.
func (r *keyMapReader) resolve(name string) *KeyMap {
	// Resolve each map once, after its base.
	if m, ok := r.resolved[name]; ok || name == "" {
		return m
	}
	d := r.dumped[name]
	m := &KeyMap{Name: name, Base: r.resolve(d.GetBase()), named: map[string]bool{}}
	r.resolved[name] = m
	r.ordered = append(r.ordered, m)
	if m.Base != nil {
		for key := range m.Base.named {
			m.named[key] = true
		}
	}

	// Gather its own keys, then its components' keys.
	r.gather(m, d)
	for _, component := range r.schema.components(name) {
		r.gatherAll(m, r.dumped[component])
	}
	return m
}

// gather adds to m the keys d itself declares and those of its embedded maps.
func (r *keyMapReader) gather(m *KeyMap, d *dump.DataMap) {
	for _, kv := range d.GetKeyValues() {
		value, ok := keyValues[kv.GetType()]
		if ok && kv.GetCount() == 1 && identifier.MatchString(kv.GetName()) && !m.named[kv.GetName()] {
			m.named[kv.GetName()] = true
			m.Keys = append(m.Keys, Key{Name: kv.GetName(), Value: value})
		}
	}
	for _, embedded := range d.GetEmbedded() {
		r.gatherAll(m, r.dumped[embedded.GetDataMap()])
	}
}

// gatherAll adds to m the keys of d and of its bases.
func (r *keyMapReader) gatherAll(m *KeyMap, d *dump.DataMap) {
	for ; d != nil; d = r.dumped[d.GetBase()] {
		r.gather(m, d)
	}
}
