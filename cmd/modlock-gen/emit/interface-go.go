package emit

import (
	"slices"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/paralin/modlock/src/wasm/sdk"
)

// goForms are the Go library's spellings.
var goForms = map[schema.Form]spelling{
	schema.Plain:     {"", "{value}"},
	schema.Number:    {"float32", "{value}"},
	schema.Written:   {"string", "{value}"},
	schema.Flag:      {"bool", "{value}"},
	schema.Ordinal:   {"uint32", "{value}"},
	schema.Named:     {"{name}", "{names}[{value}]"},
	schema.Length:    {"Length", "length({value})"},
	schema.Offset:    {"Length", "length({value})"},
	schema.Edges:     {"Edges", "edges({value})"},
	schema.Color:     {"string", "color({value})"},
	schema.Styled:    {"*Style", "wireStyle({value})"},
	schema.Nested:    {"*{name}", "wire{name}({value})"},
	schema.Listed:    {"[]{name}", "each({value}, wire{name})"},
	schema.Texts:     {"[]string", "slices.Clone({value})"},
	schema.Classes:   {"string", "classes({value})"},
	schema.Variables: {"map[string]string", "maps.Clone({value})"},
	schema.Item:      {"string", "itemID({value})"},
	schema.Tip:       {"*AbilityTip", "abilityTip({value})"},
	schema.JSON:      {"string", "{value}"},
	schema.Speaker:   {"mod.Player", "speakingName({value})"},
	schema.Steam:     {"uint64", "{value}"},
	schema.Hero:      {"uint32", "int32({value})"},
	schema.Index:     {"int", "uint32(max(0, {value}))"},
	schema.Pair:      {"[]float32", ""},
	schema.Factor:    {"[]float32", ""},
	schema.Quad:      {"[]float32", "curve({value})"},
	schema.Motion:    {"*Transition", "wireTransition({value})"},
	schema.Blend:     {"*Gradient", "gradient({value})"},
	schema.Cut:       {"*Clipping", "clip({value})"},
	schema.Moved:     {"", "transform({owner})"},
	schema.Template:  {"Node", "template({value})"},
	schema.Rows:      {"*Rows", ""},
	schema.Bound:     {"map[string]Binding", "l.bindings(n.Id, {value})"},
	schema.Heard:     {"", "{listens}"},
}

// goChoices names the Go types of the enums whose schema names another package's
// reader would not know.
var goChoices = map[string]string{"GradientShape": "Shape"}

// goOptions names the options whose names alone would say too little beside every
// other option, by the enum and the option.
var goOptions = map[string]string{
	"Overflow.show": "Visible", "Easing.out": "EaseOut", "Easing.in": "EaseIn", "Easing.in_out": "EaseInOut",
	"ClockFormat.minutes": "ClockMinutes", "ClockFormat.seconds": "ClockSeconds", "ClockFormat.tenths": "ClockTenths",
}

// goValueTypes types what a handler takes in Go.
var goValueTypes = map[string]string{
	"string": "string", "float": "float32", "bool": "bool", "index": "int", "values": "[]float32", "json": "string",
	"Wheel": "*mod.Wheel", "ActionPhase": "mod.ActionPhase", "DocumentFailure": "mod.DocumentFailure",
}

// goOption is one constant of the Go library's options.
type goOption struct {
	// Name is the constant's name.
	Name string
	// Value is its text.
	Value string
	// Type is its type, or empty for one several options share.
	Type string
	// Doc is its comment.
	Doc string
}

// writeGoInterface returns mod/ui/elements.gen.go: the elements, styles and option
// names of the Go library, with their encoding.
func writeGoInterface(s *schema.Schema) ([]byte, error) {
	ui := s.Interface.In("go", s.Gaps)
	funcs := interfaceFuncs(ui, goPublic)
	for name, f := range (template.FuncMap{
		"name": goPublic, "typ": goPropertyType, "encode": goEncode, "choice": goChoice, "options": goOptionList(ui),
		"names": goChoiceNames, "aligned": func(c *schema.Choice) bool { return c.Enum.Name == "Align" },
		"choices": func() []*schema.Choice { return uniqueChoices(append(slices.Clone(ui.Choices), ui.HudParts)) },
		"option":  goOptionName, "arguments": goHandlerArguments, "list": goIsList,
		"holdsNodes": func(e *schema.Element) bool { return e.Children == sdk.Element_NODES },
		"holdsText":  func(e *schema.Element) bool { return e.Children == sdk.Element_TEXT },
		"handled":    goHandled, "bytes": func(n int) string { return strings.Repeat("\t", n) },
	}) {
		funcs[name] = f
	}
	return renderGo("elements.go.tmpl", funcs, ui)
}

// goPublic returns name as Go exports it.
func goPublic(name string) string {
	return strings.Replace(lang.Camel(name), "SteamId", "SteamID", 1)
}

// goPropertyType returns the type of p's field.
func goPropertyType(p *schema.Property) (string, error) {
	// A style the element always draws, or a record needs, is a value.
	form, err := spellingOf(goForms, p)
	if err != nil {
		return "", err
	}
	if p.Form == schema.Styled && (p.Required || p.Name == "style" && !p.Grouped && p.Field.Number == nodeStyle) {
		return "Style", nil
	}
	if p.Form != schema.Plain {
		return form.spell(form.Type, "", goTypeName(p), ""), nil
	}

	// Presence matters for an optional field whose zero is a value.
	typ := "float32"
	if p.Field != nil {
		typ = goScalars[p.Field.Kind]
	}
	if goKeepsZero(p) {
		return "*" + typ, nil
	}
	return typ, nil
}

// nodeStyle is the number of a node's own style.
const nodeStyle = 6

// goKeepsZero reports whether a zero p differs from an unset one. An empty name
// breaks its rule, so it is the same as none.
func goKeepsZero(p *schema.Property) bool {
	return p.Field != nil && p.Field.Optional && p.Field.Prop.GetRule() == sdk.Rule_RULE_NONE
}

// goTypeName returns the name of what p holds.
func goTypeName(p *schema.Property) string {
	switch {
	case p.Choice != nil:
		return goChoice(p.Choice)
	case p.Record != nil:
		return p.Record.Name
	}
	return ""
}

// goEncode returns the expression that encodes p of the value called owner.
func goEncode(owner string, p *schema.Property, handlers []*schema.Handler) (string, error) {
	// Read the value, or the one that stands in for it.
	form, err := spellingOf(goForms, p)
	if err != nil {
		return "", err
	}
	value := owner + "." + goPublic(p.Name)
	if p.Or != "" && p.Form != schema.Heard {
		value = "pick(" + value + ", " + owner + "." + goPublic(p.Or) + ")"
	}
	typ, err := goPropertyType(p)
	if err != nil {
		return "", err
	}

	// Keep an optional value's presence, and copy what the mod may change.
	switch {
	case p.Form == schema.Heard:
		listens := owner + ".On" + lang.Camel(p.Or) + " != nil"
		if len(handlers) != 0 && owner == "e" {
			listens += " && !e.Disabled"
		}
		return listens, nil
	case p.Form == schema.Moved:
		return strings.Replace(form.Encode, "{owner}", owner, 1), nil
	case p.Form == schema.Plain && goKeepsZero(p):
		return "copied(" + value + ")", nil
	case p.Form == schema.Plain && p.Field.Optional:
		return "optional(" + value + ")", nil
	case typ == "Style":
		value = "&" + value
	}
	names := ""
	if p.Choice != nil {
		names = goChoiceNames(p.Choice)
	}
	return form.spell(form.Encode, value, goTypeName(p), names), nil
}

// goIsList reports whether p is a slice, which is unset only when it is nil.
func goIsList(p *schema.Property) bool {
	return slices.Contains([]schema.Form{schema.Edges, schema.Pair, schema.Factor}, p.Form)
}

// goChoice returns the name of c's type.
func goChoice(c *schema.Choice) string {
	if name := goChoices[c.Name]; name != "" {
		return name
	}
	return c.Name
}

// goChoiceNames returns the name of the table that encodes c.
func goChoiceNames(c *schema.Choice) string {
	return lang.LowerCamel(c.Name) + "s"
}

// goOptionName returns the constant's name of o, an option of c.
func goOptionName(c *schema.Choice, o *schema.Option) string {
	if name := goOptions[c.Name+"."+o.Name]; name != "" {
		return name
	}
	return lang.Camel(o.Name)
}

// goOptionList returns the function that lists the constants of ui's options, each
// name once.
func goOptionList(ui *schema.Interface) func() []*goOption {
	return func() []*goOption {
		// List each name once, with the choices that take it.
		var options []*goOption
		takers := map[string][]string{}
		for _, c := range uniqueChoices(append(slices.Clone(ui.Choices), ui.HudParts)) {
			for _, o := range c.Options {
				// Give a name several options share a comment that names them.
				name := goOptionName(c, o)
				takers[name] = append(takers[name], goChoice(c))
				if len(takers[name]) == 1 {
					option := &goOption{Name: name, Value: lang.LowerCamel(o.Name), Doc: schema.Rename(o.Value.Doc, o.Value.Name, name)}
					if c.Name == "ClockFormat" {
						option.Type = c.Name
					}
					options = append(options, option)
				}
			}
		}
		for _, o := range options {
			if o.Doc == "" || len(takers[o.Name]) > 1 {
				o.Doc = o.Name + " is an option of " + strings.Join(takers[o.Name], " and of ") + "."
			}
		}
		return options
	}
}

// goHandlerArguments returns the parameters of h.
func goHandlerArguments(h *schema.Handler) string {
	params := []string{"p mod.Player"}
	for _, a := range h.Arguments {
		params = append(params, a.Name+" "+goValueTypes[a.Type])
	}
	return strings.Join(params, ", ")
}

// goHandledBy is what an element's callbacks are kept as.
type goHandledBy struct {
	// Any reports whether the mod set one.
	Any string
	// Set fills the record that keeps them.
	Set string
}

// goHandled returns how the library keeps e's handlers, or nil for none.
func goHandled(e *schema.Element) *goHandledBy {
	// A range keeps its three handlers as one.
	var set, sets []string
	for _, h := range e.Handlers {
		name := "e.On" + lang.Camel(h.Name)
		set = append(set, name+" != nil")
		if h.Slot == "hold" {
			name = "e.hold"
		}
		if entry := h.Slot + ": " + name; !slices.Contains(sets, entry) {
			sets = append(sets, entry)
		}
	}
	if len(set) == 0 {
		return nil
	}
	handled := &goHandledBy{Any: strings.Join(set, " || "), Set: strings.Join(sets, ", ")}
	if e.Takes("disabled") {
		if len(set) > 1 {
			handled.Any = "(" + handled.Any + ")"
		}
		handled.Any = "!e.Disabled && " + handled.Any
	}
	return handled
}
