package schema

import (
	"slices"
	"strings"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/src/wasm/sdk"
	"github.com/pkg/errors"
)

// uiPackage is the protobuf package that declares what a mod draws.
const uiPackage = ".modlock.wasm.ui."

// The names Node's fields use in place of an element's in their on option.
const (
	// everyElement is each element but a layout, whose states its author draws.
	everyElement = "*"
	// treeOnly is no element: the library's tree fills the field itself.
	treeOnly = "tree"
)

// Interface is what a mod draws: the elements, their properties and the records
// and option names the properties hold.
type Interface struct {
	// Elements are the elements in schema order, the inputs last.
	Elements []*Element
	// Style holds the properties of a style.
	Style *Record
	// Records are the other messages a mod writes as they are, such as a shadow.
	Records []*Record
	// Choices are the enums a mod names by text.
	Choices []*Choice
	// HudParts are the parts of the game's own HUD, which a mod names in a call.
	HudParts *Choice
	// GameActions are the game's own actions, which a mod names in a call.
	GameActions *Choice
}

// newInterface resolves the interface from the boundary's messages and enums,
// and refuses a node's field that no element, tree or root takes.
func newInterface(messages map[string]*Message, enums map[string]*Enum) (*Interface, error) {
	// Find the declarations.
	r := &interfaceReader{ui: &Interface{}, records: map[*Message]*Record{}, choices: map[string]*Choice{}, seen: map[string]bool{}}
	node, style, kinds := messages[uiPackage+"Node"], messages[uiPackage+"Style"], enums[uiPackage+"Kind"]
	if node == nil || style == nil || kinds == nil {
		return nil, errors.New("the schema must declare Node, Style and Kind")
	}

	// Name the elements: the kinds, then the inputs, which share one kind.
	input := (*EnumValue)(nil)
	for _, v := range kinds.Values {
		if v.Element.GetName() != "" {
			r.element(v.Element, v, Rename(v.Doc, v.Name, v.Element.GetName()))
		}
		if v.Short == "input" {
			input = v
		}
	}
	for _, f := range node.Fields {
		if f.Element.GetName() != "" {
			e := r.element(f.Element, input, Rename(f.Doc, lang.Camel(f.Name), f.Element.GetName()))
			e.Input, e.Group = f, f
		}
	}

	// Give each element its properties.
	var err error
	if r.ui.Style, err = r.record(style); err != nil {
		return nil, err
	}
	for _, f := range node.Fields {
		if err := r.nodeField(f); err != nil {
			return nil, errors.Wrapf(err, "field Node.%s", f.Name)
		}
	}
	for _, e := range r.ui.Elements {
		if err := r.group(e); err != nil {
			return nil, errors.Wrapf(err, "element %s", e.Name)
		}
		e.Handlers = handlers[e.Name]
	}

	// Add the records a timeline and a layout's bindings hold, and the HUD parts.
	for _, name := range []string{"TimelineStep", "Binding"} {
		if _, err := r.record(messages[uiPackage+name]); err != nil {
			return nil, err
		}
	}
	r.choice(enums[uiPackage+"GradientShape"], "")
	r.ui.HudParts = r.choice(enums[uiPackage+"HudPart"], "")
	r.ui.GameActions = r.choice(enums[uiPackage+"GameAction"], "")
	for name := range faces {
		if !r.seen[name] {
			return nil, errors.Errorf("the interface's faces name %s, which no message has", name)
		}
	}
	return r.ui, nil
}

// interfaceReader resolves an Interface.
type interfaceReader struct {
	// ui is the interface being resolved.
	ui *Interface
	// records holds each record by its message.
	records map[*Message]*Record
	// choices holds each choice by its name.
	choices map[string]*Choice
	// seen holds the faces a field or record used.
	seen map[string]bool
}

// element adds an element whose node carries kind.
func (r *interfaceReader) element(option *sdk.Element, kind *EnumValue, doc string) *Element {
	e := &Element{Name: option.GetName(), Doc: doc, Kind: kind, Children: option.GetChildren()}
	r.ui.Elements = append(r.ui.Elements, e)
	return e
}

// nodeField gives the elements a field of the node names the field's property.
func (r *interfaceReader) nodeField(f *Field) error {
	// An input is an element of its own, and a root's field a call's.
	on := f.Prop.GetOn()
	switch {
	case f.Element != nil || f.Root != nil:
		return nil
	case len(on) == 0:
		return errors.New("names no element that takes it, nor the tree or the root")
	case slices.Contains(on, treeOnly):
		return nil
	}

	// Find each element.
	var taking []*Element
	for _, name := range on {
		found := filter(r.ui.Elements, func(e *Element) bool {
			return e.Name == name || name == everyElement && e.Name != "layout"
		})
		if len(found) == 0 {
			return errors.Errorf("no element is called %s", name)
		}
		taking = append(taking, found...)
	}

	// A message named for its one element holds that element's own properties.
	if len(on) == 1 && lang.LowerCamel(f.Name) == on[0] && f.Message != nil {
		taking[0].Group = f
		return nil
	}

	// A label's text is its children in every library but Go's.
	if f.Name == "text" {
		for _, e := range taking {
			if e.Children != sdk.Element_TEXT {
				return errors.Errorf("%s holds no text", e.Name)
			}
		}
		return nil
	}
	properties, err := r.properties("Node", f)
	if err != nil {
		return err
	}
	for _, e := range taking {
		if on[0] == everyElement {
			e.Shared = append(e.Shared, properties...)
		} else {
			e.Own = append(e.Own, properties...)
		}
	}
	return nil
}

// group adds the properties of e's own message.
func (r *interfaceReader) group(e *Element) error {
	if e.Group == nil {
		return nil
	}
	for _, f := range e.Group.Message.Fields {
		properties, err := r.properties(e.Group.Message.Name, f)
		if err != nil {
			return errors.Wrapf(err, "field %s", f.Name)
		}
		for _, p := range properties {
			p.Grouped = true
		}
		e.Own = append(e.Own, properties...)
	}
	return nil
}

// record returns the record m is.
func (r *interfaceReader) record(m *Message) (*Record, error) {
	// Resolve each once.
	if m == nil {
		return nil, errors.New("the schema lacks a record")
	}
	if known := r.records[m]; known != nil {
		return known, nil
	}
	record := &Record{Name: m.Name, Doc: m.Doc, Message: m, Handlers: handlers[m.Name]}
	r.records[m] = record

	// Resolve its properties, whose own records come first.
	for _, f := range m.Fields {
		properties, err := r.properties(m.Name, f)
		if err != nil {
			return nil, errors.Wrapf(err, "field %s.%s", m.Name, f.Name)
		}
		record.Properties = append(record.Properties, properties...)
	}
	if m.Name != "Style" {
		r.ui.Records = append(r.ui.Records, record)
	}
	return record, nil
}

// properties returns the property field f of the message owner stands for, with
// those its encoding reads beside it.
func (r *interfaceReader) properties(owner string, f *Field) ([]*Property, error) {
	// Start from what the field's type says and let its face say otherwise.
	key := owner + "." + f.Name
	look := faces[key]
	r.seen[key] = true
	p := &Property{
		Name: f.Name, Doc: f.Doc, Form: look.form, Field: f, Or: look.or, Required: look.required, Hidden: look.hidden,
	}
	if look.name != "" {
		p.Name = look.name
		p.Doc = Rename(p.Doc, lang.Camel(f.Name), lang.Camel(look.name))
	}
	if look.doc != "" {
		p.Doc = look.doc
	}

	// Name what the value holds.
	if p.Form == "" {
		p.Form = formOf(f)
	}
	if p.Form == "" {
		return nil, errors.Errorf("no form writes a %s", f.Kind)
	}
	beside := make([]*Property, len(look.beside))
	for i, each := range look.beside {
		beside[i] = new(*each)
	}
	if f.Enum != nil {
		p.Choice = r.choice(f.Enum, look.axis)
		for _, each := range beside {
			each.Choice = p.Choice
		}
	}
	if p.Form == Nested || p.Form == Listed || p.Form == Motion {
		var err error
		if p.Record, err = r.record(f.Message); err != nil {
			return nil, err
		}
	}
	return append(beside, p), nil
}

// formOf returns the form of a field whose face names none, or empty for a type
// no property has.
func formOf(f *Field) Form {
	switch {
	case f.Repeated && f.Prop.GetRule() == sdk.Rule_RULE_CLASS_NAME:
		return Classes
	case f.Repeated && f.Message != nil && f.Message.MapEntry:
		return Variables
	case f.Repeated && f.Kind == "string":
		return Texts
	case f.Repeated && f.Message != nil:
		return Listed
	case f.Repeated:
		return ""
	case f.Enum != nil:
		return Named
	case f.Kind == "fixed32":
		return Color
	case f.Message == nil:
		return Plain
	}
	switch f.Message.Name {
	case "Length":
		return Length
	case "Edges":
		return Edges
	case "Style":
		return Styled
	}
	return Nested
}

// choice returns the names of e along axis, a pair of names for its first and
// last values, or its own when axis is empty.
func (r *interfaceReader) choice(e *Enum, axis string) *Choice {
	// Resolve each once.
	name := e.Name + axis
	if known := r.choices[name]; known != nil {
		return known
	}
	look := choiceFaces[e.Name]
	c := &Choice{Name: e.Name, Enum: e, Doc: e.Doc, Named: look.named}
	r.choices[name] = c
	if e.Name != "HudPart" && e.Name != "GameAction" {
		r.ui.Choices = append(r.ui.Choices, c)
	}

	// Leave out a first value that stands for no choice.
	first, last, _ := strings.Cut(axis, " ")
	for i, v := range e.Values {
		short := strings.TrimPrefix(v.Short, look.prefix)
		if i == 0 && v.Number == 0 && (short == "none" || short == "default") {
			continue
		}
		switch {
		case axis != "" && short == "start":
			short = first
		case axis != "" && short == "end":
			short = last
		}
		c.Options = append(c.Options, &Option{Name: short, Value: v})
	}
	return c
}
