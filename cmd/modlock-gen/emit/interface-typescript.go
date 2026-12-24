package emit

import (
	"maps"
	"slices"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/paralin/modlock/src/wasm/sdk"
)

// typeScriptForms are the TypeScript library's spellings.
var typeScriptForms = map[schema.Form]spelling{
	schema.Plain:     {"", "{value}"},
	schema.Number:    {"number", "Number({value})"},
	schema.Written:   {"string", "String({value})"},
	schema.Flag:      {"boolean", "true"},
	schema.Ordinal:   {"number", "ordinal({value})"},
	schema.Named:     {"{name}", "{names}[{value}]"},
	schema.Length:    {"Length", "length({value})"},
	schema.Offset:    {"number | `${number}%`", "length({value})"},
	schema.Edges:     {"Edges", "edges({value})"},
	schema.Color:     {"string", "color({value})"},
	schema.Styled:    {"Style", "wireStyle({value})"},
	schema.Nested:    {"{name}", "wire{name}({value})"},
	schema.Listed:    {"readonly {name}[]", "{value}.map(wire{name})"},
	schema.Texts:     {"readonly string[]", "[...{value}]"},
	schema.Classes:   {"string", "classes({value})"},
	schema.Variables: {"Readonly<Record<string, string | number>>", "variables({value})"},
	schema.Item:      {"string", "tokenOf({value})"},
	schema.Tip:       {"AbilityTip", "tokenOf({value}.name)"},
	schema.JSON:      {"unknown", "JSON.stringify({value}) ?? ''"},
	schema.Speaker:   {"Player", "speakingName({value})"},
	schema.Steam:     {"bigint", "{value}"},
	schema.Hero:      {"number", "{value}"},
	schema.Index:     {"number", "{value}"},
	schema.Pair:      {"readonly number[]", ""},
	schema.Factor:    {"number | readonly number[]", ""},
	schema.Quad:      {"readonly number[]", "curve({value})"},
	schema.Motion:    {"number | Transition", "wireTransition(motion({value}))"},
	schema.Blend:     {"Gradient", "gradient({value}, gradientShapes)"},
	schema.Cut:       {"Clip", "clip({value})"},
	schema.Moved:     {"", "transform({owner})"},
	schema.Template:  {"Child", ""},
	schema.Rows:      {"readonly ListRow[]", ""},
	schema.Bound:     {"Readonly<Record<string, Binding>>", ""},
	schema.Heard:     {"", ""},
}

// typeScriptChoices names the types of the named choices that differ from the
// schema's.
var typeScriptChoices = map[string]string{"HeroLook": "HeroLookName"}

// typeScriptHeard types what a handler takes in TypeScript.
var typeScriptHeard = map[string]string{
	"string": "string", "float": "number", "bool": "boolean", "index": "number", "values": "number[]", "json": "unknown",
	"Wheel": "Wheel", "ActionPhase": "ActionPhase", "DocumentFailure": "DocumentFailure",
}

// typeScriptInterface writes the interface of the TypeScript library.
type typeScriptInterface struct {
	// ui is what a mod draws.
	ui *schema.Interface
	// types holds the types each property and handler has among the elements, in
	// the order first met.
	types map[string][]string
}

// writeTypeScriptTypes returns js/src/ui/types.gen.ts: the types of the elements,
// styles and options.
func writeTypeScriptTypes(s *schema.Schema) ([]byte, error) {
	return writeTypeScriptUI("ui-types.ts.tmpl", s)
}

// writeTypeScriptEncoders returns js/src/ui/encode.gen.ts: the functions that put
// the elements, styles and options on the wire.
func writeTypeScriptEncoders(s *schema.Schema) ([]byte, error) {
	return writeTypeScriptUI("ui-encode.ts.tmpl", s)
}

// writeTypeScriptUI executes the template file on what a mod draws.
func writeTypeScriptUI(file string, s *schema.Schema) ([]byte, error) {
	// Note each property's types, since one record holds every element's.
	w := &typeScriptInterface{ui: s.Interface.In("typescript", s.Gaps), types: map[string][]string{}}
	for _, e := range w.ui.Elements {
		for _, p := range e.Properties() {
			if !p.Hidden {
				typ, err := w.typ(p)
				if err != nil {
					return nil, err
				}
				w.note(p.Name, typ)
			}
		}
		for _, h := range e.Handlers {
			w.note("on_"+h.Name, w.handler(h))
		}
	}

	// Write the file.
	funcs := interfaceFuncs(w.ui, lang.LowerCamel)
	maps.Copy(funcs, template.FuncMap{
		"typ": w.typ, "encode": w.encode, "handler": w.handler, "choice": typeScriptChoice, "names": goChoiceNames,
		"choices": func() []*schema.Choice { return uniqueChoices(append(slices.Clone(w.ui.Choices), w.ui.HudParts)) },
		"merged":  w.merged, "upper": strings.ToUpper, "union": typeScriptUnion, "guarded": w.guarded, "present": w.present,
		"holdsNodes": func(e *schema.Element) bool { return e.Children == sdk.Element_NODES },
		"holdsText":  func(e *schema.Element) bool { return e.Children == sdk.Element_TEXT },
		"bare":       isBare, "whole": func(e *schema.Element) bool { return len(e.Shared) == len(w.ui.Elements[0].Shared) },
		"handled": w.handled, "optionDoc": optionDoc, "propsDoc": propsDoc, "needed": neededHandler, "plain": func(p *schema.Property) bool { return p.Form == schema.Plain },
		"written": func(p *schema.Property) bool {
			return typeScriptForms[p.Form].Encode != "" && p.Field != nil && !p.Hidden
		},
	})
	return render(file, funcs, w.ui)
}

// isBare reports whether e adds nothing to a panel, whose props it takes.
func isBare(e *schema.Element) bool {
	return len(e.Own) == 0 && len(e.Handlers) == 0 && e.Children == sdk.Element_NODES
}

// neededHandler returns the handler e does nothing without, or nil.
func neededHandler(e *schema.Element) *schema.Handler {
	i := slices.IndexFunc(e.Handlers, func(h *schema.Handler) bool { return h.Required })
	if i < 0 {
		return nil
	}
	return e.Handlers[i]
}

// note records that an element's property or handler name has the type typ.
func (w *typeScriptInterface) note(name, typ string) {
	if !slices.Contains(w.types[name], typ) {
		w.types[name] = append(w.types[name], typ)
	}
}

// merged returns the names of every element's properties and handlers in order,
// each with the type that holds them all.
func (w *typeScriptInterface) merged() []string {
	var lines []string
	for _, name := range slices.Sorted(maps.Keys(w.types)) {
		typ := strings.Join(w.types[name], " | ")
		if name == "on_change" {
			typ = "ChangeHandler"
		}
		lines = append(lines, lang.LowerCamel(name)+"?: "+typ)
	}
	return lines
}

// typ returns the public type of p.
func (w *typeScriptInterface) typ(p *schema.Property) (string, error) {
	// A choice without a type of its own lists its names.
	form, err := spellingOf(typeScriptForms, p)
	if err != nil {
		return "", err
	}
	name := ""
	switch {
	case p.Choice != nil && p.Choice.Named:
		name = typeScriptChoice(p.Choice)
	case p.Choice != nil:
		name = typeScriptUnion(p.Choice)
	case p.Record != nil:
		name = p.Record.Name
	}
	if p.Form != schema.Plain {
		return form.spell(form.Type, "", name, ""), nil
	}
	if p.Field == nil {
		return lang.TypeScript.Float, nil
	}
	return lang.TypeScript.Scalar(p.Field.ScalarKind()), nil
}

// typeScriptChoice returns the name of c's type.
func typeScriptChoice(c *schema.Choice) string {
	if name := typeScriptChoices[c.Name]; name != "" {
		return name
	}
	return c.Name
}

// typeScriptUnion returns the union of c's names.
func typeScriptUnion(c *schema.Choice) string {
	return strings.Join(lang.Quote("'", c.Names(lang.LowerCamel)), " | ")
}

// handler returns the type of h.
func (w *typeScriptInterface) handler(h *schema.Handler) string {
	// A failure the library has no name for reaches the mod as undefined.
	params := []string{"player: Player"}
	for _, a := range h.Arguments {
		mark := ""
		if a.Type == "DocumentFailure" {
			mark = "?"
		}
		params = append(params, a.Name+mark+": "+typeScriptHeard[a.Type])
	}
	return "(" + strings.Join(params, ", ") + ") => void"
}

// value returns the expression that reads p of the value called owner.
func (w *typeScriptInterface) value(owner string, p *schema.Property) string {
	return owner + "." + lang.LowerCamel(p.Name)
}

// encode returns the expression that encodes a set p of the value called owner.
func (w *typeScriptInterface) encode(owner string, p *schema.Property) (string, error) {
	// Read the property, which another element may give another type.
	form, err := spellingOf(typeScriptForms, p)
	if err != nil {
		return "", err
	}
	value := w.value(owner, p)
	if p.Or != "" {
		value = "(" + value + " ?? " + owner + "." + lang.LowerCamel(p.Or) + ")!"
	}
	if owner == "props" && len(w.types[p.Name]) > 1 && p.Form != schema.Number && p.Form != schema.Written {
		return "typeof " + value + " === '" + p.Field.TypeOf() + "' ? " + value + " : undefined", nil
	}

	// Write it.
	name, names := "", ""
	if p.Record != nil {
		name = p.Record.Name
	}
	if p.Choice != nil {
		names = goChoiceNames(p.Choice)
	}
	return strings.ReplaceAll(form.spell(form.Encode, value, name, names), "{owner}", owner), nil
}

// truthy lists the forms whose empty value a mod may write for none, such as
// `active && style`.
var truthy = []schema.Form{
	schema.Flag, schema.Ordinal, schema.Styled, schema.Nested, schema.Item, schema.Tip, schema.Speaker,
	schema.Blend, schema.Cut,
}

// present returns the condition that the mod set p of the value called owner.
func (w *typeScriptInterface) present(owner string, p *schema.Property) string {
	value := w.value(owner, p)
	switch {
	case p.Or != "":
		return "(" + value + " ?? " + owner + "." + lang.LowerCamel(p.Or) + ") !== undefined"
	case slices.Contains(truthy, p.Form):
		return value
	}
	return value + " !== undefined"
}

// guarded returns the expression that encodes p of the value called owner, or
// undefined when the mod did not set it.
func (w *typeScriptInterface) guarded(owner string, p *schema.Property) (string, error) {
	encoded, err := w.encode(owner, p)
	value := w.value(owner, p)
	if err != nil || p.Form == schema.Moved || encoded == value || strings.HasPrefix(encoded, "typeof") {
		return encoded, err
	}
	return w.present(owner, p) + " ? " + encoded + " : undefined", nil
}

// handled returns the statement that returns e's handlers, or empty for none.
func (w *typeScriptInterface) handled(e *schema.Element) string {
	// A range's three handlers and a document's two are kept as one.
	var set, entries []string
	for _, h := range e.Handlers {
		name := "props.on" + lang.Camel(h.Name)
		slot, handler := "change", "{ handler: "+name+" }"
		switch h.Slot {
		case "hold":
			handler = "{ handler: held(props) }"
		case "document":
			slot, handler = "document", "{ submit: props.onSubmit, fail: props.onFailure }"
		case "wheel", "press", "action":
			slot = h.Slot
		}
		if len(e.Handlers) > 1 && handler == "{ handler: "+name+" }" {
			handler = name + " ? " + handler + " : undefined"
		}
		if needed := neededHandler(e); needed == nil || needed == h {
			set = append(set, name)
		}
		if entry := slot + ": " + handler; !slices.Contains(entries, entry) {
			entries = append(entries, entry)
		}
	}
	if len(set) == 0 {
		return ""
	}
	return "return " + strings.Join(set, " || ") + " ? { " + strings.Join(entries, ", ") + " } : undefined"
}

// optionDoc returns o's comment, which starts with its name.
func optionDoc(o *schema.Option) string {
	return schema.Rename(o.Value.Doc, o.Value.Name, lang.LowerCamel(o.Name))
}

// propsDoc returns the comment of the type that holds e's props.
func propsDoc(e *schema.Element) string {
	article := "a "
	if strings.ContainsRune("aeiou", rune(e.Name[0])) {
		article = "an "
	}
	_, does, _ := strings.Cut(e.Doc, " ")
	return lang.Camel(e.Name) + "Props are the props of " + article + e.Name + ", which " + does
}
