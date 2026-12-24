package emit

import (
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/paralin/modlock/src/wasm/sdk"
	"github.com/pkg/errors"
)

// The languages a conformance case is written in, as they index words.
const (
	inTypeScript = iota
	inGo
	inLuau
	inPython
)

// words is one expression in each language.
type words [4]string

// sample is a value a conformance case gives a property: how a mod writes it, and
// what it sets on the message that holds the property.
type sample struct {
	// name tells the samples of one property apart, or is empty.
	name string
	// words write the value.
	words words
	// wire is what the value sets.
	wire wireMessage
}

// conformanceCase draws one element, or takes one step of a timeline, and holds
// the bytes every library must send for it.
type conformanceCase struct {
	// Name says what the case covers, such as Label.token.
	Name string
	// Source is the element or step in the library's language.
	Source string
	// Want is the encoded message in hex digits.
	Want string
}

// member is a property or handler of an element or record with the value a case
// gives it.
type member struct {
	// name is its snake_case name.
	name string
	// words write its value.
	words words
}

// conformance writes the cases that check a library's encoding against the
// schema's own. The generator reads the bytes each case must encode to from the
// schema, so a new property gets its cases with no code, and a library that
// encodes it in another way fails.
type conformance struct {
	// language indexes the language written.
	language int
	// ui is what a mod draws in the language.
	ui *schema.Interface
	// node is the Node message.
	node *schema.Message
	// covered holds the records whose every property has a case.
	covered map[string]bool
}

// writeConformance returns the conformance cases of the library of language,
// which index numbers, as the template file lays them out.
func writeConformance(file, language string, index int) func(*schema.Schema) ([]byte, error) {
	return func(s *schema.Schema) ([]byte, error) {
		// Cover every element and every step of a timeline.
		i := slices.IndexFunc(s.Messages, func(m *schema.Message) bool { return m.Full == ".modlock.wasm.ui.Node" })
		c := &conformance{language: index, ui: s.Interface.In(language, s.Gaps), node: s.Messages[i], covered: map[string]bool{}}
		elements, err := c.elements()
		if err != nil {
			return nil, err
		}
		steps, err := c.steps()
		if err != nil {
			return nil, err
		}

		// The parts of the game's HUD share one case, on the tree's root.
		root := wireMessage{}
		var parts packed
		for _, o := range c.ui.HudParts.Options {
			parts = append(parts, uint64(o.Value.Number))
		}
		root[c.node.Field("hide_hud").Number] = []any{parts}

		// Write the file.
		funcs := template.FuncMap{
			"elements": func() []conformanceCase { return elements }, "steps": func() []conformanceCase { return steps },
			"parts":   func() []string { return c.ui.HudParts.Names(func(name string) string { return c.option(name)[index] }) },
			"hudWant": func() string { return hex.EncodeToString(root.encode()) },
		}
		if index == inGo {
			return renderGo(file, funcs, s)
		}
		return render(file, funcs, s)
	}
}

// elements returns a case of each element with everything it takes set, and one of
// each value of each of its properties alone.
func (c *conformance) elements() ([]conformanceCase, error) {
	var cases []conformanceCase
	for i, e := range c.ui.Elements {
		// Sample every property once, and keep the ones the element needs.
		all := map[string][]sample{}
		var every, needed []*schema.Property
		for _, p := range e.Properties() {
			if p.Hidden {
				continue
			}
			samples, err := c.samples(p, c.fields(e, p))
			if err != nil {
				return nil, errors.Wrapf(err, "%s.%s", e.Name, p.Name)
			}
			all[p.Name] = samples
			every = append(every, p)
			if p.Required {
				needed = append(needed, p)
			}
		}

		// Draw it whole, then each property beside the needed ones. The first
		// element stands for the rest in the properties they share.
		name := lang.Camel(e.Name)
		cases = append(cases, c.element(e, name, every, e.Handlers, all, nil, 0))
		alone := e.Own
		if i == 0 {
			alone = e.Properties()
		}
		required := filterHandlers(e.Handlers, func(h *schema.Handler) bool { return h.Required })
		for _, p := range alone {
			for at, s := range all[p.Name] {
				set := needed
				if !p.Required {
					set = append(slices.Clone(needed), p)
				}
				cases = append(cases, c.element(e, name+"."+p.Name+s.name, set, required, all, p, at))
			}
		}
		for _, h := range e.Handlers {
			if !h.Required {
				cases = append(cases, c.element(e, name+".on_"+h.Name, needed, append(slices.Clone(required), h), all, nil, 0))
			}
		}
	}
	return cases, nil
}

// element returns the case called name that draws e with the first sample of each
// of properties, but the one at at of the property chosen, and with handlers.
func (c *conformance) element(
	e *schema.Element, name string, properties []*schema.Property, handlers []*schema.Handler,
	all map[string][]sample, chosen *schema.Property, at int,
) conformanceCase {
	// Name the node and its kind.
	number := func(name string) int32 { return c.node.Field(name).Number }
	node := wireMessage{number("id"): {"0"}}
	if e.Kind.Number != 0 {
		node[number("kind")] = []any{uint64(e.Kind.Number)}
	}
	own := wireMessage{}
	if e.Group != nil {
		node[e.Group.Number] = []any{own}
	}

	// Set each property on the node or on the element's own message.
	var members []member
	disabled := false
	for _, p := range properties {
		s := all[p.Name][0]
		if p == chosen {
			s = all[p.Name][at]
		}
		members = append(members, member{p.Name, s.words})
		disabled = disabled || p.Name == "disabled"
		if p.Grouped {
			own.join(s.wire, lists(e.Group.Message))
		} else {
			node.join(s.wire, lists(c.node))
		}
	}

	// A disabled element hears nothing, which some elements say on the wire.
	for _, h := range handlers {
		members = append(members, c.heard(h))
		for _, p := range e.Own {
			if p.Form == schema.Heard && p.Or == h.Name && !disabled {
				own[p.Field.Number] = []any{uint64(1)}
			}
		}
	}

	// A label's words are its children.
	text := ""
	if e.Children == sdk.Element_TEXT {
		text = "words"
		node[number("text")] = []any{text}
	}
	return conformanceCase{Name: name, Source: c.draw(e, members, text), Want: hex.EncodeToString(node.encode())}
}

// steps returns the cases of a timeline's step.
func (c *conformance) steps() ([]conformanceCase, error) {
	// A step is a record of its own, which a timeline lists.
	i := slices.IndexFunc(c.ui.Records, func(r *schema.Record) bool { return r.Name == "TimelineStep" })
	samples, err := c.record(c.ui.Records[i], false)
	cases := make([]conformanceCase, len(samples))
	for i, s := range samples {
		cases[i] = conformanceCase{"TimelineStep" + s.name, s.words[c.language], hex.EncodeToString(s.wire.encode())}
	}
	return cases, err
}

// record returns samples of r. The first time r is met, they are one with
// everything it takes and one of each value of each property beside the ones r
// needs; after that, one with its first property.
func (c *conformance) record(r *schema.Record, pointer bool) ([]sample, error) {
	// Sample each property once.
	fresh := !c.covered[r.Name]
	c.covered[r.Name] = true
	all := map[string][]sample{}
	for _, p := range r.Properties {
		if p.Hidden {
			continue
		}
		samples, err := c.samples(p, r.Properties)
		if err != nil {
			return nil, errors.Wrapf(err, "%s.%s", r.Name, p.Name)
		}
		all[p.Name] = samples
	}

	// Write the record with the first sample of each property picked, but the one
	// at at of the property chosen.
	write := func(name string, picked func(*schema.Property) bool, chosen *schema.Property, at int, handlers []*schema.Handler) sample {
		// A heard property says whether the mod listens.
		wire := wireMessage{}
		var members []member
		for _, p := range r.Properties {
			switch {
			case p.Form == schema.Heard:
				if len(handlers) != 0 {
					wire[p.Field.Number] = []any{uint64(1)}
				}
			case p.Hidden, !picked(p) && p != chosen:
			default:
				s := all[p.Name][0]
				if p == chosen {
					s = all[p.Name][at]
				}
				members = append(members, member{p.Name, s.words})
				wire.join(s.wire, lists(r.Message))
			}
		}
		for _, h := range handlers {
			members = append(members, c.heard(h))
		}
		return sample{name, recordWords(r.Name, pointer, members), wire}
	}
	required := func(p *schema.Property) bool { return p.Required }
	if !fresh {
		return []sample{write("", required, r.Properties[0], 0, nil)}, nil
	}
	samples := []sample{write("", func(*schema.Property) bool { return true }, nil, 0, r.Handlers)}
	for _, p := range r.Properties {
		for at, s := range all[p.Name] {
			samples = append(samples, write("."+p.Name+s.name, required, p, at, nil))
		}
	}
	for _, h := range r.Handlers {
		samples = append(samples, write(".on_"+h.Name, required, nil, 0, []*schema.Handler{h}))
	}
	return samples, nil
}

// fields returns the properties whose fields share the message that holds p.
func (c *conformance) fields(e *schema.Element, p *schema.Property) []*schema.Property {
	if p.Grouped {
		return e.Own
	}
	return e.Properties()
}

// lists returns the function that reports whether a field of m, by its number,
// holds a list.
func lists(m *schema.Message) func(int32) bool {
	return func(number int32) bool {
		return slices.ContainsFunc(m.Fields, func(f *schema.Field) bool { return f.Number == number && f.Repeated })
	}
}

// heard returns the member that hears h and does nothing.
func (c *conformance) heard(h *schema.Handler) member {
	return member{"on_" + h.Name, words{
		"() => {}", "func(" + unnamed(goHandlerArguments(h)) + ") {}", "function() end", "lambda *_: None",
	}}
}

// unnamed returns the types of a Go parameter list.
func unnamed(params string) string {
	types := strings.Split(params, ", ")
	for i, p := range types {
		_, types[i], _ = strings.Cut(p, " ")
	}
	return strings.Join(types, ", ")
}

// draw writes the call that builds e with members and text.
func (c *conformance) draw(e *schema.Element, members []member, text string) string {
	// Write the props as the language writes them.
	var b strings.Builder
	for i, m := range members {
		if i != 0 {
			b.WriteString(", ")
		}
		b.WriteString(memberWords(m, "=")[c.language])
	}
	props, comma := b.String(), ""
	if props != "" && text != "" {
		comma = ", "
	}
	quoted := ""
	if text != "" {
		quoted = fmt.Sprintf("%q", text)
	}

	// Join the text.
	switch c.language {
	case inTypeScript:
		if text != "" {
			quoted = "children: " + quoted
		}
		return "jsx('" + e.Name + "', { " + props + comma + quoted + " })"
	case inGo:
		if text != "" {
			quoted = "Text: " + quoted
		}
		return lang.Camel(e.Name) + "{" + props + comma + quoted + "}"
	case inLuau:
		return "ui." + luauUI.called(e) + "({ " + props + comma + quoted + " })"
	}
	if text != "" {
		quoted = "[" + quoted + "]"
	}
	return "ui." + pythonUI.called(e) + "(" + props + ")" + quoted
}

// memberWords writes m, which python sets by sign: "=" in a call or ":" in a
// record.
func memberWords(m member, sign string) words {
	python := lang.Python.Name(m.name) + "=" + m.words[inPython]
	if sign == ":" {
		python = fmt.Sprintf("%q: %s", lang.Python.Name(m.name), m.words[inPython])
	}
	return words{
		lang.LowerCamel(m.name) + ": " + m.words[inTypeScript],
		goPublic(m.name) + ": " + m.words[inGo],
		lang.Luau.Key(lang.LowerCamel(m.name)) + " = " + m.words[inLuau],
		python,
	}
}

// recordWords writes the record called name with members. Go writes its address
// when pointer is set.
func recordWords(name string, pointer bool, members []member) words {
	// Join the members in each language.
	var all words
	for i, m := range members {
		for language, each := range memberWords(m, ":") {
			if i != 0 {
				all[language] += ", "
			}
			all[language] += each
		}
	}
	address := ""
	if pointer {
		address = "&"
	}
	return words{"{ " + all[0] + " }", address + name + "{" + all[1] + "}", "{ " + all[2] + " }", "{" + all[3] + "}"}
}

// filterHandlers returns the handlers keep reports.
func filterHandlers(handlers []*schema.Handler, keep func(*schema.Handler) bool) []*schema.Handler {
	return slices.DeleteFunc(slices.Clone(handlers), func(h *schema.Handler) bool { return !keep(h) })
}
