package emit

import (
	"maps"
	"slices"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/paralin/modlock/src/wasm/sdk"
	"github.com/pkg/errors"
)

// scriptParts are the handwritten parts of the Luau and Python interface modules,
// in order. The generated types and encoders follow the first.
var scriptParts = []string{"value", "rows", "tree", "screen"}

// scriptInterface writes the interface of a script library, whose module is one
// file: the values, the types and encoders of the schema, the rows, the tree and
// the screen.
type scriptInterface struct {
	script

	// ui is what a mod draws.
	ui *schema.Interface
	// spell spells a property's name.
	spell func(string) string
	// builders holds the elements whose function has another name.
	builders map[string]string
	// forms are the library's spellings.
	forms map[schema.Form]spelling
	// arguments types what a handler takes.
	arguments map[string]string
	// tables holds the parameters the handlers of each slot are kept in, by
	// slot. A slot it lacks is one the library cannot hear.
	tables map[string]string
	// read is the expression that reads property {name} of {owner}.
	read string
	// guard is the expression {encoded} becomes when {value} may be unset, and
	// held the name {encoded} reads the value by, or empty for {value} itself.
	guard, held string
	// quote formats the union of the names of a choice.
	union func(names []string) string
}

// luauUI writes the Luau library's interface.
var luauUI = scriptInterface{
	script: script{lang.Luau},
	spell:  lang.LowerCamel,
	read:   "{owner}.{name}",
	guard:  "if {value} ~= nil then {encoded} else nil",
	union:  func(names []string) string { return strings.Join(lang.Quote("\"", names), " | ") },
	tables: map[string]string{
		"press": "presses", "text": "changes", "number": "changes", "on": "changes", "choice": "changes", "row": "changes",
		"wheel": "wheels", "hold": "holds",
	},
	arguments: map[string]string{
		"string": "string", "float": "number", "bool": "boolean", "index": "number", "values": "{ number }",
		"Wheel": "Wheel", "ActionPhase": "ActionPhase",
	},
	forms: map[schema.Form]spelling{
		schema.Plain:     {"", "{value}"},
		schema.Number:    {"number", "tonumber({value}) or 0"},
		schema.Written:   {"string", "tostring({value})"},
		schema.Flag:      {"boolean", "{value} or nil"},
		schema.Ordinal:   {"number", "math.max(0, math.modf({value}))"},
		schema.Named:     {"{name}", "{names}[{value}]"},
		schema.Length:    {"Length", "length({value})"},
		schema.Offset:    {"Length", "length({value})"},
		schema.Edges:     {"Edges", "edges({value})"},
		schema.Color:     {"string", "color({value})"},
		schema.Styled:    {"Style", "wireStyle({value})"},
		schema.Nested:    {"{name}", "wire{name}({value})"},
		schema.Listed:    {"{ {name} }", "each({value}, wire{name})"},
		schema.Texts:     {"{ string }", "table.clone({value})"},
		schema.Classes:   {"string", "classes({value})"},
		schema.Variables: {"{ [string]: string | number }", "entries({value})"},
		schema.Item:      {"string", "tokenOf({value})"},
		schema.Tip:       {"AbilityTip", "tokenOf({value}.name)"},
		schema.JSON:      {"any", "json({value})"},
		schema.Speaker:   {"Player", "speakingName({value})"},
		schema.Steam:     {"string", "{value}"},
		schema.Hero:      {"number", "{value}"},
		schema.Index:     {"number", "{value}"},
		schema.Pair:      {"{ number }", ""},
		schema.Factor:    {"number | { number }", ""},
		schema.Quad:      {"{ number }", "curve({value})"},
		schema.Motion:    {"number | Transition", "wireTransition(motion({value}))"},
		schema.Blend:     {"Gradient", "gradient({value})"},
		schema.Cut:       {"Clip", "clip({value})"},
		schema.Moved:     {"", "transform({owner})"},
		schema.Template:  {"Child", ""},
		schema.Rows:      {"{ ListRow }", ""},
		schema.Bound:     {"{ [string]: Binding }", ""},
		schema.Heard:     {"", "{owner}.{handler} ~= nil"},
	},
}

// pythonUI writes the Python library's interface.
var pythonUI = scriptInterface{
	script:   script{lang.Python},
	spell:    lang.Python.Name,
	builders: map[string]string{"list": "list_", "range": "range_"},
	read:     `{owner}.get("{name}")`,
	guard:    "None if (v := {value}) is None else {encoded}",
	held:     "v",
	union:    func(names []string) string { return "Literal[" + strings.Join(lang.Quote("\"", names), ", ") + "]" },
	tables:   luauUI.tables,
	arguments: map[string]string{
		"string": "str", "float": "float", "bool": "bool", "index": "int", "values": "list[float]",
		"Wheel": "Wheel", "ActionPhase": "ActionPhase",
	},
	forms: map[schema.Form]spelling{
		schema.Plain:     {"", "{value}"},
		schema.Number:    {"float", "float({value} or 0)"},
		schema.Written:   {"str", "str({value} or \"\")"},
		schema.Flag:      {"bool", "{value} or None"},
		schema.Ordinal:   {"int", "max(0, int({value}))"},
		schema.Named:     {"{name}", "{names}[{value}]"},
		schema.Length:    {"Length", "_length({value})"},
		schema.Offset:    {"float | Percent", "_length({value})"},
		schema.Edges:     {"Edges", "_edges({value})"},
		schema.Color:     {"str", "_color({value})"},
		schema.Styled:    {"Style", "_wire_style({value})"},
		schema.Nested:    {"{name}", "_wire_{snake}({value})"},
		schema.Listed:    {"Sequence[{name}]", "[_wire_{snake}(each) for each in {value}]"},
		schema.Texts:     {"Sequence[str]", "list({value})"},
		schema.Classes:   {"str", "_classes({value})"},
		schema.Variables: {"Mapping[str, str | float]", "_entries({value})"},
		schema.Item:      {"str", "_token_of({value})"},
		schema.Tip:       {"AbilityTip", "_token_of({value}[\"name\"])"},
		schema.JSON:      {"object", "_json({value})"},
		schema.Speaker:   {"Player", "_speaking_name({value})"},
		schema.Steam:     {"int", "{value}"},
		schema.Hero:      {"int", "{value}"},
		schema.Index:     {"int", "{value}"},
		schema.Pair:      {"tuple[float, float]", ""},
		schema.Factor:    {"float | tuple[float, float]", ""},
		schema.Quad:      {"tuple[float, float, float, float]", "_curve({value})"},
		schema.Motion:    {"float | Transition", "_wire_transition(_motion({value}))"},
		schema.Blend:     {"Gradient", "_gradient({value})"},
		schema.Cut:       {"Clip", "_clip({value})"},
		schema.Moved:     {"", "_transform({owner})"},
		schema.Template:  {"\"Child\"", ""},
		schema.Rows:      {"Rows", ""},
		schema.Bound:     {"Mapping[str, Binding]", ""},
		schema.Heard:     {"", "{owner}.get(\"{handler}\") is not None"},
	},
}

// writeScriptUI returns the interface module of the library of language, which the
// template file joins from the handwritten parts and what it generates.
func writeScriptUI(file, language string, w scriptInterface, parts []string) func(*schema.Schema) ([]byte, error) {
	return func(s *schema.Schema) ([]byte, error) {
		// Refuse an event the library keeps no handler of.
		w := w
		w.ui = s.Interface.In(language, s.Gaps)
		for _, e := range w.ui.Elements {
			for _, h := range e.Handlers {
				if w.tables[h.Slot] == "" {
					return nil, errors.Errorf("the %s library cannot hear on_%s of a %s", language, h.Name, e.Name)
				}
			}
		}

		// Write the module.
		funcs := interfaceFuncs(w.ui, w.spell)
		maps.Copy(funcs, w.funcs(template.FuncMap{
			"typ": w.typ, "encode": w.encode, "handler": w.handler, "options": w.options, "spell": w.spell,
			"called": w.called, "table": w.table, "coded": w.coded, "keeps": w.keeps, "ordered": w.ordered,
			"rename": schema.Rename, "bare": isBare,
			"optional": func(typ string) string {
				if strings.Contains(typ, " | ") && !strings.HasPrefix(typ, "{") {
					return "(" + typ + ")?"
				}
				return strings.TrimSuffix(typ, "?") + "?"
			},
			"part":       func(i int) string { return strings.TrimSpace(parts[i]) },
			"choices":    func() []*schema.Choice { return uniqueChoices(append(slices.Clone(w.ui.Choices), w.ui.HudParts)) },
			"holdsNodes": func(e *schema.Element) bool { return e.Children == sdk.Element_NODES },
			"holdsText":  func(e *schema.Element) bool { return e.Children == sdk.Element_TEXT },
			"whole":      func(e *schema.Element) bool { return len(e.Shared) == len(w.ui.Elements[0].Shared) },
			"optionDoc":  func(o *schema.Option) string { return schema.Rename(o.Value.Doc, o.Value.Name, w.spell(o.Name)) },
			"propsDoc":   propsDoc, "sealed": w.sealed, "inputs": w.inputs,
			"private": func(p *schema.Property) bool { return p.Hidden && p.Form != schema.Heard && p.Form != schema.Moved },
		}))
		return render(file, funcs, w.ui)
	}
}

// called returns the name of the function that builds e.
func (w *scriptInterface) called(e *schema.Element) string {
	if name := w.builders[e.Name]; name != "" {
		return name
	}
	return w.spell(e.Name)
}

// ordered returns the records and the style, each after the ones it holds.
func (w *scriptInterface) ordered() []*schema.Record {
	at := slices.IndexFunc(w.ui.Records, func(r *schema.Record) bool {
		return slices.ContainsFunc(r.Properties, func(p *schema.Property) bool { return p.Form == schema.Styled })
	})
	return slices.Insert(slices.Clone(w.ui.Records), at, w.ui.Style)
}

// sealed reports whether a mod writes r in place, so a strict checker may refuse a
// name r lacks. A mod may build a record of a list elsewhere, with more in it.
func (w *scriptInterface) sealed(r *schema.Record) bool {
	return !slices.Contains([]string{"RangeHandle", "TimelineStep", "Binding"}, r.Name)
}

// inputs returns the properties every input takes.
func (w *scriptInterface) inputs() []*schema.Property {
	i := slices.IndexFunc(w.ui.Elements, func(e *schema.Element) bool { return e.Input != nil })
	return slices.DeleteFunc(slices.Clone(w.ui.Elements[i].Own), func(p *schema.Property) bool { return p.Grouped })
}

// typ returns the public type of p.
func (w *scriptInterface) typ(p *schema.Property) (string, error) {
	// A choice without a type of its own lists its names.
	form, err := spellingOf(w.forms, p)
	if err != nil {
		return "", err
	}
	name := ""
	switch {
	case p.Choice != nil && p.Choice.Named:
		name = p.Choice.Name
	case p.Choice != nil:
		name = w.options(p.Choice)
	case p.Record != nil:
		name = p.Record.Name
	}
	if p.Form != schema.Plain {
		return form.spell(form.Type, "", name, ""), nil
	}
	if p.Field == nil {
		return w.Float, nil
	}
	return w.Scalar(p.Field.ScalarKind()), nil
}

// options returns the union of c's names.
func (w *scriptInterface) options(c *schema.Choice) string {
	return w.union(c.Names(w.word))
}

// word spells an option's name, which is text and so may be a reserved word.
func (w *scriptInterface) word(name string) string {
	if w.Language == lang.Luau {
		return lang.LowerCamel(name)
	}
	return name
}

// coded reports whether the names of c differ from the ones its enum has on the
// wire, so a table holds them.
func (w *scriptInterface) coded(c *schema.Choice) bool {
	return slices.ContainsFunc(c.Options, func(o *schema.Option) bool { return o.Name != o.Value.Short })
}

// table returns the name of the table that encodes c.
func (w *scriptInterface) table(c *schema.Choice) string {
	if w.Language == lang.Luau {
		return goChoiceNames(c)
	}
	return "_" + strings.ToUpper(lang.Snake(c.Name)) + "S"
}

// handler returns the type of h.
func (w *scriptInterface) handler(h *schema.Handler) string {
	var types, params []string
	for _, a := range h.Arguments {
		types = append(types, w.arguments[a.Type])
		params = append(params, a.Name+": "+w.arguments[a.Type])
	}
	if w.Language == lang.Luau {
		return "((" + strings.Join(append([]string{"player: Player"}, params...), ", ") + ") -> ())?"
	}
	return "Callable[[" + strings.Join(append([]string{"Player"}, types...), ", ") + "], object] | None"
}

// place reads the property called name of the value called owner.
func (w *scriptInterface) place(owner, name string) string {
	return strings.NewReplacer("{owner}", owner, "{name}", name).Replace(w.read)
}

// encode returns the expression that encodes p of the value called owner, or of
// nothing when the mod did not set it.
func (w *scriptInterface) encode(owner string, p *schema.Property) (string, error) {
	// Read the property, or the one that stands in for it.
	form, err := spellingOf(w.forms, p)
	if err != nil {
		return "", err
	}
	value := w.place(owner, w.spell(p.Name))
	switch {
	case p.Form == schema.Heard:
		return strings.NewReplacer("{owner}", owner, "{handler}", w.spell("on_"+p.Or)).Replace(form.Encode), nil
	case p.Form == schema.Moved:
		return strings.ReplaceAll(form.Encode, "{owner}", owner), nil
	case p.Or != "":
		value = "(" + value + " or " + w.place(owner, w.spell(p.Or)) + ")"
	}

	// Name what encodes it.
	name, names := "", ""
	if p.Record != nil {
		name = p.Record.Name
	}
	encode := form.Encode
	if p.Choice != nil {
		names = w.table(p.Choice)
		if !w.coded(p.Choice) {
			encode = "{value}"
		}
	}
	switch encode {
	case "":
		return "", nil
	case "{value}":
		return value, nil
	}

	// Encode a set value alone.
	held := value
	if w.held != "" {
		held = w.held
	}
	encode = strings.ReplaceAll(encode, "{snake}", lang.Snake(name))
	encoded := form.spell(encode, held, name, names)
	return strings.NewReplacer("{value}", value, "{encoded}", encoded).Replace(w.guard), nil
}

// kept is one handler of an element and the table its screen keeps it in.
type kept struct {
	// Table is the screen's table.
	Table string
	// Handler is the expression that reads the handler from the props.
	Handler string
}

// keeps returns the handlers of e the screen keeps.
func (w *scriptInterface) keeps(e *schema.Element) []kept {
	// A range keeps its three as one, which the library makes from its props.
	var handlers []kept
	for _, h := range e.Handlers {
		k := kept{w.tables[h.Slot], w.place("props", w.spell("on_"+h.Name))}
		if h.Slot == "hold" {
			k.Handler = map[*lang.Language]string{lang.Luau: "hold(props)", lang.Python: "_hold(props)"}[w.Language]
		}
		if !slices.Contains(handlers, k) {
			handlers = append(handlers, k)
		}
	}
	return handlers
}
