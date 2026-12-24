package emit

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/paralin/modlock/cmd/modlock-gen/items"
	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/pkg/errors"
)

// sampleItem is the item and the ability a sample names.
const sampleItem = "upgrade_magic_shield"

// alike returns words that are the same in every language.
func alike(text string) words {
	return words{text, text, text, text}
}

// option writes the name of a choice's option. Go's constants are untyped or of
// the choice's type, and a plain string fits both.
func (c *conformance) option(name string) words {
	camel := fmt.Sprintf("%q", lang.LowerCamel(name))
	return words{camel, camel, camel, fmt.Sprintf("%q", name)}
}

// numbers writes a list of numbers, which Go types as type.
func numbers(goType string, values ...string) words {
	list := strings.Join(values, ", ")
	return words{"[" + list + "]", goType + "{" + list + "}", "{ " + list + " }", "(" + list + ")"}
}

// floats returns a message whose fields hold values in order.
func floats(m *schema.Message, values ...float64) wireMessage {
	wire := wireMessage{}
	for i, value := range values {
		wire[m.Fields[i].Number] = []any{scalar(m.Fields[i], value)}
	}
	return wire
}

// chosen returns what the option o sets in f, whose first value goes unsent unless
// f tells it from none.
func chosen(f *schema.Field, o *schema.Option) wireMessage {
	if o.Value.Number == 0 && !f.Optional {
		return wireMessage{}
	}
	return wireMessage{f.Number: {uint64(o.Value.Number)}}
}

// samples returns the values the cases give p, whose message holds the fields of
// the properties beside.
func (c *conformance) samples(p *schema.Property, beside []*schema.Property) ([]sample, error) {
	// A property without a field of its own sets the ones that read it.
	if p.Field == nil {
		return c.standIn(p, beside)
	}
	f := p.Field
	one := func(name string, w words, value any) sample {
		return sample{name, w, wireMessage{f.Number: {value}}}
	}
	named := func(name string) *schema.Field {
		i := slices.IndexFunc(beside, func(q *schema.Property) bool { return q.Field != nil && q.Field.Name == name })
		return beside[i].Field
	}

	// Sample the forms that hold a plain value.
	switch p.Form {
	case schema.Plain:
		return []sample{c.plain(p)}, nil
	case schema.Number:
		return []sample{one("", alike("1.5"), scalar(f, 1.5))}, nil
	case schema.Written:
		return []sample{one("", alike(`"a"`), "a")}, nil
	case schema.Flag:
		return []sample{one("", words{"true", "true", "true", "True"}, uint64(1))}, nil
	case schema.Ordinal, schema.Index, schema.Hero:
		return []sample{one("", alike("3"), uint64(3))}, nil
	case schema.Steam:
		return []sample{one("", words{"76561197960287930n", "76561197960287930", `"76561197960287930"`, "76561197960287930"}, scalar64(f, 76561197960287930))}, nil
	case schema.Color:
		return []sample{
			one("", alike(`"#11223344"`), fixed32(0x11223344)),
			one(" without alpha", alike(`"#112233"`), fixed32(0x112233ff)),
		}, nil
	case schema.Texts:
		return []sample{{"", words{`["a", "b"]`, `[]string{"a", "b"}`, `{ "a", "b" }`, `["a", "b"]`}, wireMessage{f.Number: {"a", "b"}}}}, nil
	case schema.Classes:
		return []sample{{"", alike(`"a b"`), wireMessage{f.Number: {"a", "b"}}}}, nil
	case schema.JSON:
		return []sample{one("", words{"{ a: 1 }", "`{\"a\":1}`", "{ a = 1 }", `{"a": 1}`}, `{"a":1}`)}, nil
	case schema.Item:
		return []sample{one("", alike(fmt.Sprintf("%q", sampleItem)), scalar(f, float64(items.ID(sampleItem))))}, nil
	case schema.Speaker:
		// A player without a connection has a name nobody holds.
		return []sample{one("", words{"new Player(4)", "mod.PlayerOf(4)", "modlock.Player.new(4)", "Player(4)"}, "#4")}, nil
	case schema.Tip:
		player := named("ability_player")
		return []sample{{"", words{
			fmt.Sprintf("{ name: %q, player: new Player(4) }", sampleItem),
			fmt.Sprintf("&AbilityTip{Name: %q, Player: mod.PlayerOf(4)}", sampleItem),
			fmt.Sprintf("{ name = %q, player = modlock.Player.new(4) }", sampleItem),
			fmt.Sprintf(`{"name": %q, "player": Player(4)}`, sampleItem),
		}, wireMessage{f.Number: {scalar(f, float64(items.ID(sampleItem)))}, player.Number: {uint64(4)}}}}, nil
	case schema.Variables:
		entry := wireMessage{1: {"a"}, 2: {"1"}}
		return []sample{one("", words{"{ a: 1 }", `map[string]string{"a": "1"}`, "{ a = 1 }", `{"a": 1}`}, entry)}, nil
	case schema.Named:
		var samples []sample
		for _, o := range p.Choice.Options {
			samples = append(samples, sample{" " + o.Name, c.option(o.Name), chosen(f, o)})
		}
		return samples, nil
	}
	return c.composed(p, beside)
}

// plain returns the sample of a value the library copies.
func (c *conformance) plain(p *schema.Property) sample {
	// Pick a value of the field's type.
	f := p.Field
	w, value := alike("3"), any(uint64(3))
	switch f.Kind {
	case "bool":
		w, value = words{"true", "true", "true", "True"}, uint64(1)
	case "string":
		w, value = alike(`"a"`), "a"
	case "float", "double":
		w, value = alike("1.5"), scalar(f, 1.5)
	}

	// Go keeps a zero apart from none with a pointer.
	if goKeepsZero(p) {
		w[inGo] = "new(" + goScalars[f.Kind] + "(" + w[inGo] + "))"
	}
	return sample{"", w, wireMessage{f.Number: {value}}}
}

// scalar64 returns value as a 64-bit field of f's type holds it.
func scalar64(f *schema.Field, value uint64) any {
	if f.Kind == "fixed64" {
		return fixed64(value)
	}
	return value
}

// composed returns the samples of the forms that hold a message.
func (c *conformance) composed(p *schema.Property, beside []*schema.Property) ([]sample, error) {
	// Wrap what the message holds in p's field.
	f := p.Field
	if f.Message == nil {
		return nil, errors.Errorf("no sample of a %s", p.Form)
	}
	m := f.Message
	holds := func(name string, w words, value wireMessage) sample {
		return sample{name, w, wireMessage{f.Number: {value}}}
	}
	wrap := func(samples []sample, w func(words) words) []sample {
		for i, s := range samples {
			samples[i] = holds(s.name, w(s.words), s.wire)
		}
		return samples
	}
	asIs := func(w words) words { return w }

	// Sample each way to write the value.
	switch p.Form {
	case schema.Length, schema.Offset:
		samples := []sample{
			holds("", words{"3", "Px(3)", "3", "3"}, wireMessage{m.Field("pixels").Number: {scalar(m.Field("pixels"), 3)}}),
			holds(" percent", words{`"50%"`, "Percent(50)", `"50%"`, "ui.pct(50)"}, wireMessage{m.Field("percent").Number: {scalar(m.Field("percent"), 50)}}),
		}
		if p.Form == schema.Length {
			samples = append(samples,
				holds(" fit", words{`"fit"`, "FitChildren", `"fit"`, `"fit"`}, wireMessage{m.Field("fit_children").Number: {uint64(1)}}),
				holds(" fill", words{`"fill"`, "Fill", `"fill"`, `"fill"`}, wireMessage{m.Field("fill").Number: {scalar(m.Field("fill"), 1)}}),
			)
		}
		return samples, nil
	case schema.Edges:
		return []sample{
			holds("", words{"3", "Edges{3}", "3", "3"}, floats(m, 3, 3, 3, 3)),
			holds(" pair", numbers("Edges", "1", "2"), floats(m, 1, 2, 1, 2)),
			holds(" each", numbers("Edges", "1", "2", "3", "4"), floats(m, 1, 2, 3, 4)),
		}, nil
	case schema.Quad:
		return []sample{holds("", numbers("[]float32", "0.25", "0.5", "0.75", "1.5"), floats(m, 0.25, 0.5, 0.75, 1.5))}, nil
	case schema.Styled:
		pointer, err := goPropertyType(p)
		if err != nil {
			return nil, err
		}
		samples, err := c.record(c.ui.Style, pointer != "Style")
		return wrap(samples, asIs), err
	case schema.Nested:
		samples, err := c.record(p.Record, true)
		return wrap(samples, asIs), err
	case schema.Listed:
		samples, err := c.record(p.Record, false)
		return wrap(samples, func(w words) words {
			return words{"[" + w[0] + "]", "[]" + p.Record.Name + "{" + w[1] + "}", "{ " + w[2] + " }", "[" + w[3] + "]"}
		}), err
	case schema.Motion:
		samples, err := c.record(p.Record, true)
		seconds := holds(" seconds", words{"1.5", "&Transition{Seconds: 1.5}", "1.5", "1.5"}, wireMessage{m.Field("seconds").Number: {scalar(m.Field("seconds"), 1.5)}})
		return append(wrap(samples, asIs), seconds), err
	case schema.Bound:
		i := slices.IndexFunc(c.ui.Records, func(r *schema.Record) bool { return r.Name == "Binding" })
		samples, err := c.record(c.ui.Records[i], false)
		for _, s := range samples {
			s.wire[m.Field("panel").Number] = []any{"a"}
		}
		return wrap(samples, func(w words) words {
			return words{"{ a: " + w[0] + " }", `map[string]Binding{"a": ` + w[1] + "}", "{ a = " + w[2] + " }", `{"a": ` + w[3] + "}"}
		}), err
	case schema.Template:
		label := slices.IndexFunc(c.ui.Elements, func(e *schema.Element) bool { return e.Name == "label" })
		row := wireMessage{m.Field("kind").Number: {uint64(c.ui.Elements[label].Kind.Number)}, m.Field("text").Number: {"x"}}
		return []sample{holds("", words{"jsx('label', { children: \"x\" })", `Text("x")`, `ui.label({ "x" })`, `ui.label()["x"]`}, row)}, nil
	case schema.Rows:
		i := slices.IndexFunc(beside, func(q *schema.Property) bool { return q.Name == "total" })
		row := wireMessage{m.Field("key").Number: {"a"}, m.Field("fields").Number: {wireMessage{1: {"b"}, 2: {"c"}}}}
		return []sample{{"", words{
			`[{ key: "a", fields: { b: "c" } }]`, `NewRows(Row{Key: "a", Fields: map[string]string{"b": "c"}})`,
			`{ { key = "a", fields = { b = "c" } } }`, `ui.Rows([{"key": "a", "fields": {"b": "c"}}])`,
		}, wireMessage{f.Number: {row}, beside[i].Field.Number: {uint64(1)}}}}, nil
	case schema.Blend:
		stop := func(at float64, color uint32) wireMessage {
			// The first place, 0, goes unsent.
			stops := m.Field("stops").Message
			wire := wireMessage{stops.Field("color").Number: {fixed32(color)}}
			if at != 0 {
				wire[stops.Field("at").Number] = []any{scalar(stops.Field("at"), at)}
			}
			return wire
		}
		shape, stops := m.Field("shape"), m.Field("stops").Number
		even := wireMessage{stops: {stop(0, 0x112233ff), stop(1, 0x44556677)}}
		placed := wireMessage{shape.Number: {uint64(shape.Enum.Values[1].Number)}, stops: {stop(0.25, 0x112233ff), stop(0.75, 0x44556677)}}
		if shape.Enum.Values[1].Short != "right" {
			return nil, errors.New("the second shape of a gradient is no longer right")
		}
		return []sample{
			holds("", recordOf("Gradient", member{"shape", c.option("right")}, member{"colors", colors}, member{"at", numbers("[]float32", "0.25", "0.75")}), placed),
			holds(" spaced evenly", recordOf("Gradient", member{"colors", colors}), even),
		}, nil
	case schema.Cut:
		rect, radial := m.Field("rect"), m.Field("radial")
		return []sample{
			holds("", recordOf("Clipping", member{"rect", numbers("[]float32", "1", "2", "3", "4")}), wireMessage{rect.Number: {floats(rect.Message, 1, 2, 3, 4)}}),
			holds(" slice", recordOf("Clipping", member{"center", numbers("[]float32", "1", "2")}, member{"start", alike("3")}, member{"sweep", alike("4")}), wireMessage{radial.Number: {floats(radial.Message, 1, 2, 3, 4)}}),
		}, nil
	}
	return nil, errors.Errorf("no sample of a %s", p.Form)
}

// colors are the colors of a sample gradient.
var colors = words{`["#112233", "#44556677"]`, `[]string{"#112233", "#44556677"}`, `{ "#112233", "#44556677" }`, `["#112233", "#44556677"]`}

// recordOf writes a record the libraries write by hand, as Go calls it.
func recordOf(name string, members ...member) words {
	return recordWords(name, true, members)
}

// standIn returns the samples of a property that others encode: one they fall back
// to, or a part of a style's transform.
func (c *conformance) standIn(p *schema.Property, beside []*schema.Property) ([]sample, error) {
	// Set every field that falls back to it.
	if p.Choice != nil {
		var samples []sample
		for _, o := range p.Choice.Options {
			wire := wireMessage{}
			for _, q := range beside {
				if q.Or == p.Name && q.Field != nil {
					maps.Copy(wire, chosen(q.Field, o))
				}
			}
			samples = append(samples, sample{" " + o.Name, c.option(o.Name), wire})
		}
		return samples, nil
	}

	// Set the parts of the transform it names, alone or as x and y.
	i := slices.IndexFunc(beside, func(q *schema.Property) bool { return q.Form == schema.Moved })
	if i < 0 {
		return nil, errors.New("nothing encodes it")
	}
	transform := beside[i].Field
	set := func(name string, w words, x, y float64) sample {
		moved := wireMessage{}
		for _, part := range transform.Message.Fields {
			switch part.Name {
			case p.Name, p.Name + "_x":
				moved[part.Number] = []any{scalar(part, x)}
			case p.Name + "_y":
				moved[part.Number] = []any{scalar(part, y)}
			}
		}
		return sample{name, w, wireMessage{transform.Number: {moved}}}
	}
	switch p.Form {
	case schema.Pair:
		return []sample{set("", numbers("[]float32", "1", "2"), 1, 2)}, nil
	case schema.Factor:
		return []sample{set("", numbers("[]float32", "1", "2"), 1, 2), set(" both ways", words{"3", "[]float32{3}", "3", "3"}, 3, 3)}, nil
	}
	return []sample{set("", alike("1.5"), 1.5, 0)}, nil
}
