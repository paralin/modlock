package emit

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
)

// python writes the Python library's module.
type python struct {
	script

	// library is the handwritten part, without the methods.
	library string
	// bodies holds the handwritten methods of each class by its name, as the
	// lines of the class body.
	bodies map[string]string
}

// WritePython returns python/modlock/__init__.py: the calls, classes, types and
// event dispatch of the Python library, followed by library, its handwritten
// part.
func WritePython(s *schema.Schema, library string) ([]byte, error) {
	// Join the shared tables and events with this language's own spelling.
	w := newPython(s, library)
	funcs := tableFuncs(s, keep)
	maps.Copy(funcs, pythonEventFuncs(s, w))
	maps.Copy(funcs, template.FuncMap{
		"library":   func() string { return w.library },
		"methods":   func(c *schema.Class) string { return w.bodies[c.Name] },
		"codecEnum": func(e *schema.Enum) bool { return slices.Contains(s.Python.Enums, e) },
		"spelling":  func() func(string) string { return keep },
		"members":   pythonMembers, "literal": literal, "member": w.member, "params": w.params, "request": w.request,
		"class": w.class, "read": w.read, "descriptor": w.descriptor,
	})
	return render("init.py.tmpl", w.funcs(funcs), s)
}

// newPython returns a writer that ends the module with library and gives the
// classes of s the methods library declares. The library writes a class's
// methods as the body of a class named after it, such as _PlayerMethods for
// Player, which keeps the file valid Python.
func newPython(s *schema.Schema, library string) *python {
	w := &python{script: script{lang.Python}, bodies: map[string]string{}}
	for _, c := range s.Classes {
		// Find the class that holds the methods.
		before, after, found := strings.Cut(library, "class _"+c.Name+"Methods:\n")
		if !found {
			continue
		}

		// Cut its indented and blank lines out of the library.
		end := 0
		for line := range strings.Lines(after) {
			if line[0] != ' ' && strings.TrimSpace(line) != "" {
				break
			}
			end += len(line)
		}
		w.bodies[c.Name] = strings.TrimRight(after[:end], "\n") + "\n"
		library = before + after[end:]
	}
	w.library = library
	return w
}

// pythonMembers returns the members of m's dataclass, which holds each case of a
// keyed union under its own name.
func pythonMembers(m *schema.Message) []*schema.Member {
	// Other messages hold a oneof as one member.
	if !m.IsUnion() {
		return m.Members()
	}

	// Hold every case.
	members := make([]*schema.Member, len(m.Fields))
	for i, f := range m.Fields {
		members[i] = &schema.Member{Message: m, Field: f}
	}
	return members
}

// member returns the annotation and default of one member of a dataclass. A mod
// leaves out a member with a default; the rest it writes.
func (w *python) member(m *schema.Member) string {
	// A oneof may hold none of its fields.
	name := w.Name(m.Name()) + ": "
	if m.Oneof != nil {
		return name + w.union(m.Oneof) + " | None = None"
	}

	// Default a field to what the decoder gives an unset one.
	f, t := m.Field, w.typ(m.Field)
	switch {
	case f.Repeated:
		return name + t + " = dataclasses.field(default_factory=lambda: " + t + "())"
	case f.Optional, f.Oneof != nil, f.Enum != nil && m.Message.Output, f.Message != nil && f.Message.IsBareUnion():
		return name + t + " | None = None"
	case f.Message != nil, f.Enum != nil, f.Class != nil:
		return name + t
	}
	return name + t + " = " + map[string]string{"bool": "False", "str": `""`, "bytes": `b""`, "float": "0.0", "int": "0"}[t]
}

// params returns the parameter list of c, its receiver included.
func (w *python) params(c *schema.Call) string {
	// Lead with the receiver.
	var params []string
	if c.Class != nil {
		params = append(params, "self")
	}
	if c.Options {
		params = append(params, "options: "+c.Request.Name)
	}

	// Type each argument.
	for _, p := range c.Params {
		typ := ""
		if p.Oneof != nil {
			typ = w.union(p.Oneof)
		} else {
			typ = w.typ(p.Field)
		}
		if p.Optional() {
			typ += " | None = None"
		}
		params = append(params, w.Name(p.Name())+": "+typ)
	}
	return strings.Join(params, ", ")
}

// request returns the expression that builds c's request.
func (w *python) request(c *schema.Call) string {
	// Options are the request, joined by the receiver.
	if c.Options && c.Receiver != nil {
		return fmt.Sprintf("_with(options, %q, self)", c.Receiver.Name)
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
		members = append(members, fmt.Sprintf("%q: %s", c.Receiver.Name, self))
	}
	for _, p := range c.Params {
		name := w.Name(p.Name())
		members = append(members, fmt.Sprintf("%q: %s", name, name))
	}
	return "{" + strings.Join(members, ", ") + "}"
}

// class returns the class the codec decodes m to, or None for a dict, which
// holds a message only the library itself encodes or decodes.
func (w *python) class(m *schema.Message) string {
	if name := m.Mapped(); name != "" {
		return name
	}
	if m.Public() && !m.IsBareUnion() {
		return m.Name
	}
	return w.Nil
}

// read returns the expression that reads c's result from response.
func (w *python) read(c *schema.Call) string {
	// Return the whole union response, or unwrap and wrap one field.
	if c.ReturnsResponse() {
		return "response"
	}
	name := w.Name(c.Result.Name)
	value := fmt.Sprintf("response[%q]", name)
	if w.class(c.Response) != w.Nil {
		value = "response." + name
	}
	if c.Result.Class != nil && len(c.Response.Fields) == 1 && c.Response.Fields[0].Class == nil {
		value = c.Result.Class.Name + "(" + value + ")"
	}
	if c.ReadAs != nil {
		value = fmt.Sprintf("_field_read(%s, %s)", w.Name(c.ReadAs.Name()), value)
	}
	return value
}

// descriptor returns the arguments of the wire.Field that describes f to the
// codec.
func (w *python) descriptor(f *schema.Field) (string, error) {
	// Describe the wire field and its presence.
	kind, err := codecKind(f)
	args := []string{fmt.Sprintf("%d, %q, %q", f.Number, w.Name(f.Name), kind)}
	if f.Repeated {
		args = append(args, "repeated=True")
	} else if f.IsPresent() {
		args = append(args, "optional=True")
	}
	if f.IsMap() {
		args = append(args, "map=True")
	}
	if f.Oneof != nil && !f.Oneof.Keyed() {
		args = append(args, fmt.Sprintf("oneof=%q", w.Name(f.Oneof.Name)))
	}

	// Name the message, enum or class it holds.
	if f.Message != nil {
		args = append(args, fmt.Sprintf("message=%q", f.Message.Name))
		if f.Message.IsBareUnion() {
			args = append(args, fmt.Sprintf("union=%q", w.Name(f.Message.Union().Name)))
		}
	}
	if f.Enum != nil {
		args = append(args, "enum=_"+f.Enum.Name)
	}
	if f.Class != nil {
		args = append(args, fmt.Sprintf("cls=%s, key=%q", f.Class.Name, f.Class.Keyed().Key))
	}
	if f.IsHero() {
		args = append(args, "resolve=_hero_name")
	}
	return strings.Join(args, ", "), err
}

// literal returns the declaration of e's type, one value a line when it is long.
func literal(e *schema.Enum) string {
	values := lang.Quote(`"`, e.Names(keep))
	line := fmt.Sprintf("type %s = Literal[%s]\n", e.Name, strings.Join(values, ", "))
	if len(line) <= 120 {
		return line
	}
	return fmt.Sprintf("type %s = Literal[\n    %s,\n]\n", e.Name, strings.Join(values, ",\n    "))
}

// keep spells a schema name as it is, in snake_case.
func keep(name string) string {
	return name
}
