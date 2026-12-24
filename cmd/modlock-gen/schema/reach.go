package schema

// reach is what some roots reach through their fields.
type reach struct {
	// messages holds the reached messages, the roots included.
	messages map[*Message]bool
	// enums holds the reached enums.
	enums map[*Enum]bool
}

// newReach returns what roots reach.
func newReach(roots ...*Message) *reach {
	r := &reach{messages: map[*Message]bool{}, enums: map[*Enum]bool{}}
	for _, m := range roots {
		r.addMessage(m)
	}
	return r
}

// addMessage adds m and everything it reaches.
func (r *reach) addMessage(m *Message) {
	if r.messages[m] {
		return
	}
	r.messages[m] = true
	for _, f := range m.Fields {
		r.addField(f)
	}
}

// addField adds the type of f and everything it reaches.
func (r *reach) addField(f *Field) {
	switch {
	case f.Message != nil:
		r.addMessage(f.Message)
	case f.Enum != nil:
		r.enums[f.Enum] = true
	}
}
