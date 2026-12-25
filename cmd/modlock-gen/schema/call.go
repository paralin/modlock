package schema

import (
	"strings"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/pkg/errors"
)

// Call is one Host method as the libraries present it.
type Call struct {
	*Method
	// Label is the call's name in lowerCamel form.
	Label string
	// Class is the class the call is a method of, or nil for a free function.
	Class *Class
	// Receiver is the request field that holds Class.
	Receiver *Field
	// Options marks a request that is one options argument.
	Options bool
	// Params are the positional arguments, without the receiver.
	Params []*Member
	// Result is the response field the call returns, or nil when it returns
	// whether it succeeded. A union response returns itself, through a field
	// without a name whose message is the response.
	Result *Field
	// ReadAs is the parameter that says how the host reads the schema field
	// the call returns, or nil for a call that returns no such value.
	ReadAs *Member
}

// newCall resolves how the libraries present the Host method m.
func newCall(classes []*Class, m *Method) (*Call, error) {
	// A class that lists m, or whose field comes first, makes the call its method.
	c := &Call{Method: m, Label: lang.LowerCamel(m.Name), Options: strings.HasSuffix(m.Request.Name, "Options")}
	if class := receiverOf(classes, m); class != nil {
		c.Receiver = m.Request.Fields[0]
		c.Class = class
		c.Label = lang.LowerCamel(strings.Replace(m.Name, c.Class.Noun, "", 1))
	}

	// An options request is one argument; others are positional, and a caller
	// can leave out only the last ones.
	if c.Options {
		m.Request.Receiver = c.Receiver
	} else {
		c.Params = m.Request.Members()
		if c.Receiver != nil {
			c.Params = c.Params[1:]
		}
	}
	for i := 1; i < len(c.Params); i++ {
		if c.Params[i-1].Optional() && !c.Params[i].Optional() {
			return nil, errors.Errorf("%s: optional %s precedes required %s", m.Name, c.Params[i-1].Name(), c.Params[i].Name())
		}
	}

	// Return the response's one value.
	switch {
	case m.Response.IsUnion():
		c.Result = &Field{Kind: "message", Message: m.Response}
	case len(m.Response.Fields) == 1:
		c.Result = resultOf(classes, m, m.Response.Fields[0])
	case !m.Response.IsEmpty():
		return nil, errors.Errorf("%s: a response holds at most one field or one oneof", m.Name)
	}
	if f := c.Result; f != nil && !f.Repeated && f.Message != nil && f.Message.Name == "FieldValue" {
		for _, p := range c.Params {
			if p.Field != nil && p.Field.Enum != nil && p.Field.Enum.Name == "FieldType" {
				c.ReadAs = p
			}
		}
	}
	return c, nil
}

// ReturnsResponse reports whether c returns its whole response, a union, rather
// than one field of it.
func (c *Call) ReturnsResponse() bool {
	return c.Result != nil && c.Result.Name == ""
}
