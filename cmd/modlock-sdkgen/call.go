package main

import (
	"fmt"
	"strings"

	"github.com/aperturerobotics/protobuf-go-lite/types/descriptorpb"
)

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
	// readAs is the parameter that says how the host reads the schema field
	// the call returns, or nil for a call that returns no such value.
	readAs *param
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

// fields returns the fields a parameter stands for.
func (p *param) fields() []*field {
	if p.oneof != nil {
		return p.oneof.fields
	}
	return []*field{p.field}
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
		if class := m.receiver(); class != nil {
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
			c.result = m.result(m.response.fields[0])
		default:
			return nil, fmt.Errorf("%s: a response holds at most one field or one oneof", m.name)
		}
		if f := c.result; f != nil && !f.repeated && f.message != nil && f.message.name == "FieldValue" {
			for _, p := range c.params {
				if p.field != nil && p.field.enum != nil && p.field.enum.name == "FieldType" {
					c.readAs = p
				}
			}
		}
		calls = append(calls, c)
	}
	return calls, nil
}
