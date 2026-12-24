package emit

import (
	"regexp"
	"slices"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/pkg/errors"
)

// spelling is how a library writes a property of one form: Type is its public
// type, and Encode the expression that puts it on the wire. In both, {value}
// stands for the property, {name} for the type's name and {names} for the table
// of a choice's names.
type spelling struct {
	// Type is the public type.
	Type string
	// Encode is the expression that encodes a set value.
	Encode string
}

// capital matches a word a schema comment writes with a capital, as it writes a
// field's name.
var capital = regexp.MustCompile(`\b[A-Z]\w*\b`)

// nodeWords writes a schema comment, which speaks of the wire's nodes, for a mod,
// which draws elements.
var nodeWords = strings.NewReplacer("A node", "An element", "a node", "an element", "node", "element")

// interfaceFuncs returns the template functions that write what a mod draws, with
// names as spell gives them.
func interfaceFuncs(ui *schema.Interface, spell func(string) string) template.FuncMap {
	// List the names a comment may hold.
	names := map[string]string{}
	add := func(properties []*schema.Property, handlers []*schema.Handler) {
		for _, p := range properties {
			names[lang.Camel(p.Name)] = spell(p.Name)
		}
		for _, h := range handlers {
			names["On"+lang.Camel(h.Name)] = spell("on_" + h.Name)
		}
	}
	for _, e := range ui.Elements {
		add(e.Properties(), e.Handlers)
	}
	for _, record := range append([]*schema.Record{ui.Style}, ui.Records...) {
		add(record.Properties, record.Handlers)
	}

	// A comment keeps the name of what it describes, and respells the others.
	respell := func(doc string) string {
		return capital.ReplaceAllStringFunc(nodeWords.Replace(doc), func(word string) string {
			if name, ok := names[word]; ok {
				return name
			}
			return word
		})
	}
	return template.FuncMap{
		"ui":      func() *schema.Interface { return ui },
		"respell": respell,
		"doc":     func(width int, doc string) string { return lang.Reflow(columns-width, respell(doc)) },
		"about": func(name, doc string) string {
			_, says, _ := strings.Cut(doc, " ")
			return lang.Reflow(columns, name+" "+respell(says))
		},
	}
}

// spell fills the places of format in for p, whose value is the expression value.
func (s spelling) spell(format, value, name, names string) string {
	return strings.NewReplacer("{value}", value, "{name}", name, "{names}", names).Replace(format)
}

// spellingOf returns how a library whose forms are spellings writes p.
func spellingOf(spellings map[schema.Form]spelling, p *schema.Property) (spelling, error) {
	s, ok := spellings[p.Form]
	if !ok {
		return s, errors.Errorf("property %s: the library writes no %s", p.Name, p.Form)
	}
	return s, nil
}

// uniqueChoices joins the choices that share a type, such as the two alignments.
func uniqueChoices(choices []*schema.Choice) []*schema.Choice {
	// Join each choice with those of its name that came before.
	var joined []*schema.Choice
	at := map[string]*schema.Choice{}
	for _, c := range choices {
		known := at[c.Name]
		if known == nil {
			known = new(*c)
			known.Options = nil
			at[c.Name] = known
			joined = append(joined, known)
		}
		for _, o := range c.Options {
			if !slices.ContainsFunc(known.Options, func(k *schema.Option) bool { return k.Name == o.Name }) {
				known.Options = append(known.Options, o)
			}
		}
	}
	return joined
}
