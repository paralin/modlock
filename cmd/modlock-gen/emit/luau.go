package emit

import (
	"fmt"
	"maps"
	"regexp"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
)

// luauMethod matches a method the handwritten library adds to a class, such as
// function Player.seat(self: Player, options: Seating?): boolean, with the
// comment lines above it.
var luauMethod = regexp.MustCompile(`(?m)((?:^--.*\n)*)^function (\w+)\.(\w+)\((self: \w+(?:, .*)?)\)(?:: (.*))?\n`)

// luau writes the Luau library's module.
type luau struct {
	script

	// library is the handwritten part, whose class methods join each class's
	// type.
	library string
}

// WriteLuau returns luau/modlock/init.luau: the calls, classes, types and event
// dispatch of the Luau library, followed by library, its handwritten part.
func WriteLuau(s *schema.Schema, library string) ([]byte, error) {
	// Join the shared tables and events with this language's own spelling.
	w := newLuau(library)
	funcs := tableFuncs(s, lang.LowerCamel)
	maps.Copy(funcs, luauEventFuncs(s, w))
	maps.Copy(funcs, template.FuncMap{
		"library": func() string { return w.library },
		"typ":     w.typ, "member": w.member, "partial": w.partial, "params": w.params, "request": w.request,
		"index": w.index, "read": w.read, "methods": w.methods, "descriptor": w.descriptor,
	})
	return render("init.luau.tmpl", w.funcs(funcs), s)
}

// newLuau returns a writer that ends the module with library.
func newLuau(library string) *luau {
	return &luau{script: script{lang.Luau}, library: library}
}

// member returns the type field of one member of a message.
func (w *luau) member(m *schema.Member) string {
	name := w.Key(lang.LowerCamel(m.Name())) + ": "
	switch {
	case m.Oneof != nil:
		return name + "(" + w.union(m.Oneof) + ")?"
	case m.Omissible():
		return name + w.typ(m.Field) + "?"
	}
	return name + w.typ(m.Field)
}

// partial returns the type field of a member a constructor may leave out.
func (w *luau) partial(m *schema.Member) string {
	return strings.TrimSuffix(w.member(m), "?") + "?"
}

// params returns the parameter list of c, its receiver included.
func (w *luau) params(c *schema.Call) string {
	// Lead with the receiver.
	var params []string
	if c.Class != nil {
		params = append(params, "self: "+c.Class.Name)
	}
	if c.Options {
		params = append(params, "options: "+c.Request.Name)
	}

	// Type each argument.
	for _, p := range c.Params {
		typ := ""
		if p.Oneof != nil {
			typ = "(" + w.union(p.Oneof) + ")"
		} else {
			typ = w.typ(p.Field)
		}
		if p.Optional() {
			typ += "?"
		}
		params = append(params, w.Name(lang.LowerCamel(p.Name()))+": "+typ)
	}
	return strings.Join(params, ", ")
}

// request returns the expression that builds c's request.
func (w *luau) request(c *schema.Call) string {
	// Options are the request, joined by the receiver.
	if c.Options && c.Receiver != nil {
		return fmt.Sprintf("with(options, %q, self)", lang.LowerCamel(c.Receiver.Name))
	}
	if c.Options {
		return "options"
	}

	// Name the receiver and each argument.
	var members []string
	if c.Receiver != nil {
		self := "self"
		if c.Receiver.Class == nil {
			self += "." + c.Class.Keyed().Key
		}
		members = append(members, lang.LowerCamel(c.Receiver.Name)+" = "+self)
	}
	for _, p := range c.Params {
		name := lang.LowerCamel(p.Name())
		members = append(members, w.Key(name)+" = "+w.Name(name))
	}
	if len(members) == 0 {
		return "{}"
	}
	return "{ " + strings.Join(members, ", ") + " }"
}

// read returns the expression that reads c's result from response.
func (w *luau) read(c *schema.Call) string {
	// Unwrap the response field and wrap it when a class makes it.
	if c.ReturnsResponse() {
		return "response"
	}
	value := "response" + w.index(c.Result)
	if c.Result.Class != nil && len(c.Response.Fields) == 1 && c.Response.Fields[0].Class == nil {
		value = c.Result.Class.Name + ".new(" + value + ")"
	}
	if c.ReadAs != nil {
		value = fmt.Sprintf("fieldRead(%s, %s)", w.Name(c.ReadAs.Name()), value)
	}
	return value
}

// index returns the expression suffix that reads f from a table.
func (w *luau) index(f *schema.Field) string {
	name := lang.LowerCamel(f.Name)
	if key := w.Key(name); key != name {
		return key
	}
	return "." + name
}

// methods returns the type fields of the methods the handwritten library adds
// to c. The library defines them on the class's table itself.
func (w *luau) methods(c *schema.Class) string {
	var b strings.Builder
	for _, m := range luauMethod.FindAllStringSubmatch(w.library, -1) {
		// Skip another class's method.
		doc, class, name, params, result := m[1], m[2], m[3], m[4], m[5]
		if class != c.Name {
			continue
		}

		// Declare it under its comment.
		for line := range strings.Lines(doc) {
			b.WriteString("\t" + line)
		}
		if result == "" {
			result = "()"
		}
		fmt.Fprintf(&b, "\t%s: (%s) -> %s,\n", name, params, result)
	}
	return b.String()
}

// descriptor returns the members of the table that describes f to the codec.
func (w *luau) descriptor(f *schema.Field) (string, error) {
	// Describe the wire field and its presence.
	kind, err := codecKind(f)
	members := []string{fmt.Sprintf("number = %d, name = %q, kind = %q", f.Number, lang.LowerCamel(f.Name), kind)}
	if f.Repeated {
		members = append(members, "repeated = true")
	} else if f.IsPresent() {
		members = append(members, "optional = true")
	}
	if f.IsMap() {
		members = append(members, "map = true")
	}
	if f.Oneof != nil && !f.Oneof.Keyed() {
		members = append(members, fmt.Sprintf("oneof = %q", lang.LowerCamel(f.Oneof.Name)))
	}

	// Name the message, enum or class it holds.
	if f.Message != nil {
		members = append(members, fmt.Sprintf("message = %q", f.Message.Name))
		if f.Message.IsBareUnion() {
			members = append(members, fmt.Sprintf("union = %q", lang.LowerCamel(f.Message.Union().Name)))
		}
	}
	if f.Enum != nil {
		members = append(members, "enum = "+f.Enum.Name)
	}
	if f.Class != nil {
		members = append(members, fmt.Sprintf("class = %s, key = %q", f.Class.Name, f.Class.Keyed().Key))
	}

	// Say how the library presents the value.
	if f.ScalarKind() == "id" {
		members = append(members, "id = true")
	}
	if f.IsHero() {
		members = append(members, "resolve = heroName")
	}
	return strings.Join(members, ", "), err
}
