package emit

import (
	"cmp"
	"fmt"
	"go/token"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/pkg/errors"
)

// goScalars maps each scalar protobuf type to its Go type.
var goScalars = map[string]string{
	"double": "float64", "float": "float32", "bool": "bool", "string": "string", "bytes": "[]byte",
	"int32": "int32", "sint32": "int32", "sfixed32": "int32", "uint32": "uint32", "fixed32": "uint32",
	"int64": "int64", "sint64": "int64", "sfixed64": "int64", "uint64": "uint64", "fixed64": "uint64",
}

// golang writes the Go library's generated file.
type golang struct {
	// imports maps the alias of each generated package the file names to its
	// import path.
	imports map[string]string
}

// goCall is the Go spelling of one call.
type goCall struct {
	// Name is the function's name.
	Name string
	// Receiver declares the method's receiver, or is empty for a function.
	Receiver string
	// Type is the result list.
	Type string
	// Fail is the statement that returns err.
	Fail string
	// Setup holds the statements that build the request.
	Setup string
	// Request is the expression that holds the request.
	Request string
}

// WriteGo returns mod/host.gen.go: the calls, classes, types and event dispatch
// of the Go library. The library writes an interned class by hand, since its key
// carries the connection the mod saw it in.
func WriteGo(s *schema.Schema) ([]byte, error) {
	// Render the file, whose body names the packages it imports.
	w := &golang{imports: map[string]string{}}
	return renderGo("host.go.tmpl", template.FuncMap{
		"imports": func() map[string]string { return w.imports },
		"geometry": func() *schema.File {
			return &schema.File{GoPath: schema.ModulePath + "/src/geometry", GoName: "geometry"}
		},
		"pb": w.pb, "rename": schema.Rename, "base": goBase, "cases": goCases, "params": goParams, "resolve": w.resolve, "decode": goDecode,
	}, s)
}

// pb returns the Go name of name, a type declared in file, importing its package
// under the package's name suffixed with pb, so no parameter named after a
// package shadows it.
func (w *golang) pb(file *schema.File, name string) string {
	alias := file.GoName + "pb"
	w.imports[alias] = file.GoPath
	return alias + "." + name
}

// resolve spells c in Go.
func (w *golang) resolve(c *schema.Call) (*goCall, error) {
	// Name the function, its receiver and its results.
	g := &goCall{Name: cmp.Or(c.Call.GetGoName(), lang.Camel(c.Label)), Type: "error", Fail: "return err", Request: "request"}
	if c.Class != nil {
		g.Receiver = fmt.Sprintf("(%s %s) ", goReceiver(c.Class), c.Class.Name)
	}
	if f := c.Result; f != nil {
		g.Type = "(" + goType(f) + ", error)"
		g.Fail = "return " + goZero(f) + ", err"
	}

	// Build the request, as one expression when it needs no statements.
	m := c.Request
	if m.IsEmpty() {
		g.Request = "&" + w.pb(m.File, m.Name) + "{}"
		return g, nil
	}
	if c.Options {
		return g, w.copyOptions(c, g)
	}
	return g, w.buildRequest(c, g)
}

// copyOptions makes the request of g from c's options. A request with a receiver
// or a hero's name is a copy, so the call leaves the mod's options unchanged.
func (w *golang) copyOptions(c *schema.Call, g *goCall) error {
	// Replace each hero name with the game's name.
	var heroes strings.Builder
	for _, f := range c.Request.Fields {
		name := lang.Camel(f.Name)
		switch {
		case !f.IsHero():
		case f.Oneof != nil:
			fmt.Fprintf(&heroes, "if hero, ok := request.%s.(*%s); ok {\nhero.%s = heroName(hero.%s)\n}\n",
				lang.Camel(f.Oneof.Name), w.pb(c.Request.File, c.Request.Name+"_"+name), name, name)
		case f.Repeated:
			fmt.Fprintf(&heroes, "for i, hero := range request.%s {\nrequest.%s[i] = heroName(hero)\n}\n", name, name)
		case f.Optional:
			return errors.Errorf("%s.%s: the Go library resolves no optional hero", c.Request.Name, f.Name)
		default:
			fmt.Fprintf(&heroes, "request.%s = heroName(request.%s)\n", name, name)
		}
	}

	// Send the options themselves when nothing changes them.
	if c.Receiver == nil && heroes.Len() == 0 {
		g.Request = "options"
		return nil
	}
	g.Setup = fmt.Sprintf("request := options.CloneVT()\nif request == nil {\nrequest = &%s{}\n}\n", c.Request.Name)
	if c.Receiver != nil {
		g.Setup += fmt.Sprintf("request.%s = %s\n", lang.Camel(c.Receiver.Name), goKey(c.Class, goReceiver(c.Class)))
	}
	g.Setup += heroes.String()
	return nil
}

// buildRequest makes the request of g from c's receiver and arguments.
func (w *golang) buildRequest(c *schema.Call, g *goCall) error {
	// Start with the receiver.
	var members []string
	set := func(f *schema.Field, value string) { members = append(members, lang.Camel(f.Name)+": "+value) }
	if c.Receiver != nil {
		set(c.Receiver, goKey(c.Class, goReceiver(c.Class)))
	}

	// Set each argument in the literal, or in a statement when its encoding can
	// fail. A nil value leaves an optional union out.
	var later strings.Builder
	for _, p := range c.Params {
		f, arg := p.Field, goName(p.Name())
		switch {
		case f == nil:
			later.WriteString(w.setOneof(c.Request, p.Oneof, arg, g.Fail))
		case f.IsUnion() && f.Repeated:
			fmt.Fprintf(&later, "for _, value := range %s {\nencoded, err := to%s(value)\nif err != nil {\n%s\n}\nrequest.%s = append(request.%s, encoded)\n}\n",
				arg, f.Message.Name, g.Fail, lang.Camel(f.Name), lang.Camel(f.Name))
		case f.IsUnion():
			encode := fmt.Sprintf("encoded, err := to%s(%s)\nif err != nil {\n%s\n}\nrequest.%s = encoded\n",
				f.Message.Name, arg, g.Fail, lang.Camel(f.Name))
			if f.Optional {
				encode = fmt.Sprintf("if %s != nil {\n%s}\n", arg, encode)
			}
			later.WriteString(encode)
		case f.Class != nil:
			set(f, goKey(f.Class, arg))
		case f.IsHero() && (f.Repeated || f.Optional):
			return errors.Errorf("%s: the Go library resolves only a single hero argument", c.Name)
		case f.IsHero():
			set(f, "heroName("+arg+")")
		default:
			set(f, arg)
		}
	}

	// Pass the literal itself when nothing follows it.
	literal := fmt.Sprintf("&%s{%s}", w.pb(c.Request.File, c.Request.Name), strings.Join(members, ", "))
	if later.Len() == 0 && c.Result == nil {
		g.Request = literal
		return nil
	}
	g.Setup = "request := " + literal + "\n" + later.String()
	return nil
}

// setOneof returns statements that set the oneof o of request, an m, from arg, a
// value of one of its cases' types.
func (w *golang) setOneof(m *schema.Message, o *schema.Oneof, arg, fail string) string {
	// Set the case of each type.
	var b strings.Builder
	fmt.Fprintf(&b, "switch %s := %s.(type) {\n", arg, arg)
	for _, f := range o.Fields {
		value := arg
		if f.IsHero() {
			value = "heroName(" + arg + ")"
		}
		name := lang.Camel(f.Name)
		fmt.Fprintf(&b, "case %s:\nrequest.%s = &%s{%s: %s}\n", goBase(f), lang.Camel(o.Name), w.pb(m.File, m.Name+"_"+name), name, value)
	}

	// Refuse a value of any other type.
	err := fmt.Sprintf("fmt.Errorf(\"%s is a %s, not %%T\", %s)", arg, goCases(o), arg)
	return b.String() + "default:\n" + strings.TrimSuffix(fail, "err") + err + "\n}\n"
}

// goParams returns the parameter list of c, naming a type once for neighbors
// that share it.
func goParams(c *schema.Call) string {
	// Options are one argument.
	if c.Options {
		return "options *" + c.Request.Name
	}

	// Type each argument, a oneof as any of its cases' types.
	types := make([]string, len(c.Params))
	for i, p := range c.Params {
		types[i] = "any"
		if p.Field != nil {
			types[i] = goType(p.Field)
		}
	}
	params := make([]string, len(c.Params))
	for i, p := range c.Params {
		params[i] = goName(p.Name())
		if i+1 == len(types) || types[i+1] != types[i] {
			params[i] += " " + types[i]
		}
	}
	return strings.Join(params, ", ")
}

// goZero returns the value a call returns for f with an error.
func goZero(f *schema.Field) string {
	switch {
	case f.Repeated, f.Optional, f.Message != nil, f.Kind == "bytes":
		return "nil"
	case f.Class != nil:
		return f.Class.Name + "{}"
	case f.Kind == "bool":
		return "false"
	case f.Kind == "string":
		return `""`
	}
	return "0"
}

// goDecode returns the expression that reads c's result from response.
func goDecode(c *schema.Call) string {
	// A union is the whole response.
	f := c.Result
	if c.ReturnsResponse() {
		return "from" + f.Message.Name + "(response)"
	}

	// Present a class or a union as the library does.
	value := "response.Get" + lang.Camel(f.Name) + "()"
	switch {
	case f.Class != nil:
		value = goMake(f.Class, value)
	case f.IsUnion():
		value = "from" + f.Message.Name + "(" + value + ")"
	case f.Optional && f.Message == nil:
		value = "response." + lang.Camel(f.Name)
	}
	if c.ReadAs != nil {
		value = fmt.Sprintf("fieldRead(%s, %s)", goName(c.ReadAs.Name()), value)
	}
	return value
}

// goType returns the Go type of a field as a mod passes or reads it. The Go
// protobuf code gives an optional bytes field a plain slice, nil when unset.
func goType(f *schema.Field) string {
	if f.Repeated {
		return "[]" + goBase(f)
	}
	if f.Optional && f.Message == nil && f.Kind != "bytes" {
		return "*" + goBase(f)
	}
	return goBase(f)
}

// goBase returns the Go type of one value of a field.
func goBase(f *schema.Field) string {
	switch {
	case f.Class != nil:
		return f.Class.Name
	case f.IsUnion():
		return "any"
	case f.Message != nil && f.Message.Mapped() != "":
		return "*" + f.Message.Mapped()
	case f.Message != nil:
		return "*" + f.Message.Name
	case f.Enum != nil:
		return f.Enum.Name
	}
	return goScalars[f.Kind]
}

// goCases joins the types of o's cases as "a, b or c".
func goCases(o *schema.Oneof) string {
	// Type each case.
	types := make([]string, len(o.Fields))
	for i, f := range o.Fields {
		types[i] = goBase(f)
	}

	// Set the last one off.
	last := len(types) - 1
	if last == 0 {
		return types[0]
	}
	return strings.Join(types[:last], ", ") + " or " + types[last]
}

// goName returns the name of a parameter, in lowerCamel form and never a Go
// keyword.
func goName(name string) string {
	name = lang.LowerCamel(name)
	if name == "type" {
		return "kind"
	}
	if token.IsKeyword(name) {
		return name + "Value"
	}
	return name
}

// goReceiver returns the receiver variable of a class's methods.
func goReceiver(c *schema.Class) string {
	return strings.ToLower(c.Name[:1])
}

// goKey returns the expression that reads the key of the value v of class c.
func goKey(c *schema.Class, v string) string {
	if c.Interned {
		return v + "." + c.GoKey + "()"
	}
	return v + "." + c.Keyed().GoKey
}

// goMake returns the expression that makes the value of class c with key.
func goMake(c *schema.Class, key string) string {
	// Return an interned constructor or a plain struct literal.
	if c.Interned {
		return c.Name + "Of(" + key + ")"
	}
	if c.Parent == nil {
		return fmt.Sprintf("%s{%s: %s}", c.Name, c.GoKey, key)
	}
	alias := ""
	if c.GoAlias != "" {
		alias = fmt.Sprintf(", %s: %s", c.GoAlias, key)
	}
	return fmt.Sprintf("%s{%s: %s%s}", c.Name, c.Parent.Name, goMake(c.Parent, key), alias)
}
