package main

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

// set returns the members of items as a set.
func set[T comparable](items []T) map[T]bool {
	s := map[T]bool{}
	for _, item := range items {
		s[item] = true
	}
	return s
}
