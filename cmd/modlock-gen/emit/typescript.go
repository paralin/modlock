package emit

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/pkg/errors"
)

// typeScript writes the TypeScript library's module.
type typeScript struct {
	script

	// imports maps the alias of each generated module the file names to its path.
	imports map[string]string
}

// newTypeScript returns a writer that has named no module.
func newTypeScript() *typeScript {
	return &typeScript{script: script{lang.TypeScript}, imports: map[string]string{}}
}

// WriteTypeScript returns js/src/host.gen.ts: the calls, classes, types and
// event dispatch of the TypeScript library.
func WriteTypeScript(s *schema.Schema) ([]byte, error) {
	w := newTypeScript()
	return render("host.ts.tmpl", w.funcs(template.FuncMap{
		"imports": func() map[string]string { return w.imports },
		"pb":      w.pb, "member": w.member, "params": w.params, "send": w.send, "handle": w.handle, "converts": converts,
		"encode": w.encode, "encodeOneof": w.encodeOneof, "encodeMember": w.encodeMember,
		"decode": w.decode, "decodeMember": w.decodeMember, "decodeResult": w.decodeResult, "converted": w.converted,
		"last": func(i int, fields []*schema.Field) bool { return i == len(fields)-1 },
	}), s)
}

// pb returns the TypeScript name of name, a type declared in file, importing its
// generated module under the schema file's name suffixed with Pb. Several schema
// files can share one Go package but generate separate TypeScript modules.
func (w *typeScript) pb(file *schema.File, name string) string {
	module := strings.TrimSuffix(file.Path, ".proto")
	alias := lang.LowerCamel(path.Base(module)) + "Pb"
	w.imports[alias] = "../../" + module + ".pb.js"
	return alias + "." + name
}

// member returns the declaration of one member of an interface. A mod may pass a
// read-only array for a repeated field it writes.
func (w *typeScript) member(m *schema.Member) string {
	// Mark what a mod only reads and what may be missing.
	head, mark := "", ""
	if !m.Message.Input {
		head = "readonly "
	}
	if m.Omissible() {
		mark = "?"
	}

	// Type the member.
	typ := ""
	if m.Oneof == nil && !m.Message.Input {
		typ = w.typ(m.Field)
	} else {
		typ = w.input(m)
	}
	return head + lang.LowerCamel(m.Name()) + mark + ": " + typ
}

// input returns the type a mod passes for m.
func (w *typeScript) input(m *schema.Member) string {
	if m.Oneof != nil {
		return w.union(m.Oneof)
	}
	if m.Field.Repeated {
		return "readonly " + w.typ(m.Field)
	}
	return w.typ(m.Field)
}

// params returns the parameter list of c.
func (w *typeScript) params(c *schema.Call) string {
	if c.Options {
		return "options: " + c.Request.Name
	}
	params := make([]string, len(c.Params))
	for i, p := range c.Params {
		mark := ""
		if p.Optional() {
			mark = "?"
		}
		params[i] = lang.LowerCamel(p.Name()) + mark + ": " + w.input(p)
	}
	return strings.Join(params, ", ")
}

// send returns the expression that makes the call c and returns the encoded
// response.
func (w *typeScript) send(c *schema.Call) (string, error) {
	request, err := w.request(c)
	switch {
	case c.ReadOnly:
		return fmt.Sprintf("callRead('%s', %s)", c.Name, request), err
	case c.Call.GetKeepsPawns():
		return fmt.Sprintf("callKeep('%s', %s)", c.Name, request), err
	case c.Class != nil && c.Class.Extended:
		return fmt.Sprintf("call('%s', %s, this.keepsPawns())", c.Name, request), err
	}
	return fmt.Sprintf("call('%s', %s)", c.Name, request), err
}

// request returns the expression that encodes c's request.
func (w *typeScript) request(c *schema.Call) (string, error) {
	// An empty request crosses the boundary without a message.
	m := c.Request
	if m.IsEmpty() {
		return "new Uint8Array()", nil
	}

	// A free call's options are the request, converted when they need it.
	encoder := w.pb(m.File, m.Name) + ".toBinary"
	if c.Options && c.Receiver == nil {
		if converts(m) {
			return encoder + "(to" + m.Name + "(options))", nil
		}
		return encoder + "(options)", nil
	}

	// Join the receiver and the arguments as one literal.
	var members []string
	if c.Receiver != nil {
		members = append(members, lang.LowerCamel(c.Receiver.Name)+": this."+c.Class.Keyed().Key)
	}
	if c.Options {
		members = append(members, "...to"+m.Name+"(options)")
	}
	for _, p := range c.Params {
		name := lang.LowerCamel(p.Name())
		value, err := w.encodeArgument(p, name)
		if err != nil {
			return "", err
		}
		if value != name {
			name += ": " + value
		}
		members = append(members, name)
	}
	return encoder + "({ " + strings.Join(members, ", ") + " })", nil
}

// handle returns the statements that run the event m on the mod's handlers and
// return its encoded reply.
func (w *typeScript) handle(m *schema.Event) string {
	// Decode the event for its handler.
	event := ""
	if !m.Request.IsEmpty() {
		event = fmt.Sprintf("from%s(%s.fromBinary(input))", m.Request.Name, w.pb(m.Request.File, m.Request.Name))
	}
	run := fmt.Sprintf("handlers.%s(%s)", lang.LowerCamel(m.Name), event)

	// Encode the answer when the event has one.
	if m.Response.IsEmpty() {
		return run + "\n        return reply()"
	}
	if converts(m.Response) {
		run = fmt.Sprintf("to%s(%s)", m.Response.Name, run)
	}
	return fmt.Sprintf("return reply(%s.toBinary(%s))", w.pb(m.Response.File, m.Response.Name), run)
}

// converts reports whether encoding a value of m changes it, so m needs a to
// function. A repeated field converts because a mod may pass a read-only array,
// which the encoder copies.
func converts(m *schema.Message) bool {
	if m.Receiver != nil || len(m.Oneofs) != 0 {
		return true
	}
	return slices.ContainsFunc(m.Fields, func(f *schema.Field) bool {
		return f.Repeated || f.Class != nil || f.Enum != nil || f.IsHero() || f.Kind == "int32" ||
			f.Message != nil && f.Message.Mapped() == "" && converts(f.Message)
	})
}

// encode returns the expression that encodes value, one value of f.
func (w *typeScript) encode(f *schema.Field, value string) string {
	switch {
	case f.Class != nil:
		return value + "." + f.Class.Keyed().Key
	case f.Enum != nil:
		return fmt.Sprintf("%sValues[%s]", lang.LowerCamel(f.Enum.Name), value)
	case f.Message != nil && f.Message.Mapped() == "" && converts(f.Message):
		return fmt.Sprintf("to%s(%s)", f.Message.Name, value)
	case f.Kind == "int32":
		return fmt.Sprintf("int32(%s)", value)
	case f.IsHero():
		return fmt.Sprintf("heroName(%s)", value)
	}
	return value
}

// encodeArgument returns the expression that encodes value, the member m, which
// may be undefined when m is an optional field.
func (w *typeScript) encodeArgument(m *schema.Member, value string) (string, error) {
	// A oneof picks its case by the value's type.
	if m.Oneof != nil {
		return w.encodeOneof(m.Oneof, value)
	}

	// Pass an omitted list or optional field through as undefined.
	f := m.Field
	element := w.encode(f, "v")
	switch {
	case f.Repeated && element != "v":
		return fmt.Sprintf("%s?.map((v) => %s)", value, element), nil
	case f.Repeated:
		return value + "?.slice()", nil
	case f.Optional && element != "v":
		return fmt.Sprintf("%s === undefined ? undefined : %s", value, w.encode(f, value)), nil
	}
	return w.encode(f, value), nil
}

// encodeMember returns the expression that encodes value, the member m of an
// interface, whose oneof may be undefined.
func (w *typeScript) encodeMember(m *schema.Member, value string) (string, error) {
	encoded, err := w.encodeArgument(m, value)
	if m.Oneof != nil {
		encoded = value + " === undefined ? undefined : " + encoded
	}
	return encoded, err
}

// encodeOneof returns the expression that encodes value, of one of o's cases'
// types, as o's wire form. Each case must differ in its typeof.
func (w *typeScript) encodeOneof(o *schema.Oneof, value string) (string, error) {
	if kind := o.SharedKind(); kind != "" {
		return "", errors.Errorf("oneof %s has two cases of typeof %s", o.Name, kind)
	}
	expression := "undefined"
	for _, f := range slices.Backward(o.Fields) {
		// Keep the case's type, which scriptc needs to lay out the record.
		encoded := w.encode(f, fmt.Sprintf("(%s as %s)", value, w.base(f)))
		expression = fmt.Sprintf("typeof %s === '%s' ? { case: '%s' as const, value: %s } : %s",
			value, f.TypeOf(), lang.LowerCamel(f.Name), encoded, expression)
	}
	return expression, nil
}

// decode returns the expression that decodes value, one present value of f.
func (w *typeScript) decode(f *schema.Field, value string) string {
	switch {
	case f.Class != nil && f.Class.Interned:
		return fmt.Sprintf("%s.of(%s)", f.Class.Name, value)
	case f.Class != nil:
		return fmt.Sprintf("new %s(%s)", f.Class.Name, value)
	case f.Enum != nil:
		return fmt.Sprintf("%sNames[%s]", lang.LowerCamel(f.Enum.Name), value)
	case f.Message == nil:
		return value
	case f.Message.Mapped() != "":
		return fmt.Sprintf("%s(%s)", lang.LowerCamel(f.Message.Mapped()), value)
	}
	return fmt.Sprintf("from%s(%s)", f.Message.Name, value)
}

// converted returns the cases of o whose decoding changes their value.
func (w *typeScript) converted(o *schema.Oneof) []*schema.Field {
	var converted []*schema.Field
	for _, f := range o.Fields {
		if w.decode(f, "v") != "v" {
			converted = append(converted, f)
		}
	}
	return converted
}

// decodeMember returns the expression that decodes value, the wire form of m,
// filling an unset field with its zero.
func (w *typeScript) decodeMember(m *schema.Member, value string) string {
	// Decode a oneof's case before erasing its discriminator. A case that needs
	// no conversion passes its value through; when every case converts, nothing
	// is left to pass, and the plain value would widen the union.
	if m.Oneof != nil {
		cases := w.converted(m.Oneof)
		decoded := value + "?.value"
		if len(cases) == len(m.Oneof.Fields) {
			decoded = "undefined"
		}
		for _, f := range cases {
			decoded = fmt.Sprintf("%s?.case === %q ? %s : (%s)", value, lang.LowerCamel(f.Name), w.decode(f, value+".value"), decoded)
		}
		return decoded
	}
	return w.decodeField(m.Field, value)
}

// decodeField returns the expression that decodes value, the wire field f,
// filling an unset field with its zero.
func (w *typeScript) decodeField(f *schema.Field, value string) string {
	element := w.decode(f, "v")
	switch {
	case f.Repeated && (f.Enum != nil || f.IsUnion()):
		return fmt.Sprintf("known(%s, (v) => %s)", value, element)
	case f.Repeated && element != "v":
		return fmt.Sprintf("(%s ?? []).map((v) => %s)", value, element)
	case f.Repeated:
		return value + " ?? []"
	case f.Optional && element != "v":
		return fmt.Sprintf("%s === undefined ? undefined : %s", value, w.decode(f, value))
	case f.Optional, f.IsUnion(), f.Message != nil && f.Message.Mapped() != "":
		return w.decode(f, value)
	case f.Message != nil:
		return w.decode(f, value+" ?? {}")
	}
	return w.decode(f, value+" ?? "+zero(f))
}

// decodeResult returns the expression that decodes what c returns from its
// response.
func (w *typeScript) decodeResult(c *schema.Call) string {
	// A union is the whole response.
	f, value := c.Result, "response"
	if !c.ReturnsResponse() {
		value += "." + lang.LowerCamel(c.Result.Name)
	}

	// A response without its message has no result.
	var decoded string
	if f.Message != nil && !f.Repeated && !f.Optional && !f.IsUnion() {
		decoded = fmt.Sprintf("%s === undefined ? undefined : %s", value, w.decode(f, value))
	} else {
		decoded = w.decodeField(f, value)
	}
	if c.ReadAs != nil {
		return fmt.Sprintf("fieldRead(%s, %s)", lang.LowerCamel(c.ReadAs.Name()), decoded)
	}
	return decoded
}

// zero returns the TypeScript value of an unset scalar field.
func zero(f *schema.Field) string {
	return map[string]string{"boolean": "false", "string": "''", "object": "new Uint8Array()", "bigint": "0n", "number": "0"}[f.TypeOf()]
}
