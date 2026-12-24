package sdk

import (
	"strings"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/pkg/errors"
)

// skipped are Host methods the libraries call by hand instead of through a
// generated function: Ui takes the interface tree each library builds, and
// Players answers from the roster PlayersChanged keeps.
var skipped = map[string]bool{"Ui": true, "Players": true}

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
}

// newCall resolves how the libraries present the Host method m.
func newCall(m *Method) (*Call, error) {
	// A first field that holds a class makes the call its method.
	c := &Call{Method: m, Label: lang.LowerCamel(m.Name), Options: strings.HasSuffix(m.Request.Name, "Options")}
	if !m.Request.IsEmpty() && m.Request.Fields[0].Class != nil {
		c.Receiver = m.Request.Fields[0]
		c.Class = c.Receiver.Class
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
		c.Result = m.Response.Fields[0]
	case !m.Response.IsEmpty():
		return nil, errors.Errorf("%s: a response holds at most one field or one oneof", m.Name)
	}
	return c, nil
}

// ReturnsResponse reports whether c returns its whole response, a union, rather
// than one field of it.
func (c *Call) ReturnsResponse() bool {
	return c.Result != nil && c.Result.Name == ""
}
