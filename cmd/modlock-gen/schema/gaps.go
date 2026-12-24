package schema

import (
	"slices"
	"strings"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/pkg/errors"
)

// gapsFile lists the public names some of the mod libraries lack.
const gapsFile = "cmd/modlock-gen/gaps.txt"

// gapLanguages are the languages a gap may name.
var gapLanguages = []string{"typescript", "go", "luau", "python"}

// Gaps holds the public names each library lacks, by language and then by the
// name, such as Style.turn.
type Gaps map[string]map[string]bool

// ParseGaps reads the lines of gapsFile, such as "python Style.turn", and refuses
// one that names nothing ui declares. A line that starts with # is a comment.
func ParseGaps(text string, ui *Interface) (Gaps, error) {
	// Name everything a line may leave out.
	names := map[string]bool{}
	for _, e := range ui.Elements {
		addNames(names, lang.Camel(e.Name), e.Own, e.Handlers)
		addNames(names, "Element", e.Shared, nil)
		addNames(names, lang.Camel(e.Name), e.Shared, nil)
	}
	for _, record := range append([]*Record{ui.Style}, ui.Records...) {
		addNames(names, record.Name, record.Properties, record.Handlers)
	}

	// Read each line.
	gaps := Gaps{}
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		language, name, _ := strings.Cut(line, " ")
		switch {
		case !slices.Contains(gapLanguages, language):
			return nil, errors.Errorf("gap %q names no library", line)
		case !names[name]:
			return nil, errors.Errorf("gap %q matches nothing in the schema", line)
		case gaps[language][name]:
			return nil, errors.Errorf("gap %q is listed twice", line)
		}
		if gaps[language] == nil {
			gaps[language] = map[string]bool{}
		}
		gaps[language][name] = true
	}
	return gaps, nil
}

// addNames adds owner and each name it holds to names.
func addNames(names map[string]bool, owner string, properties []*Property, handlers []*Handler) {
	names[owner] = true
	for _, p := range properties {
		if !p.Hidden {
			names[owner+"."+p.Name] = true
		}
	}
	for _, h := range handlers {
		names[owner+".on_"+h.Name] = true
	}
}

// In returns ui without what language lacks.
func (ui *Interface) In(language string, gaps Gaps) *Interface {
	// Leave out whole elements and records, then their properties.
	missing := gaps[language]
	if len(missing) == 0 {
		return ui
	}
	kept := *ui
	kept.Elements, kept.Records = nil, nil
	for _, e := range ui.Elements {
		name := lang.Camel(e.Name)
		if missing[name] {
			continue
		}
		e = new(*e)
		e.Shared = filter(e.Shared, func(p *Property) bool { return !missing["Element."+p.Name] && !missing[name+"."+p.Name] })
		e.Own = filter(e.Own, func(p *Property) bool { return !missing[name+"."+p.Name] })
		e.Handlers = filter(e.Handlers, func(h *Handler) bool { return !missing[name+".on_"+h.Name] })
		kept.Elements = append(kept.Elements, e)
	}
	for _, record := range ui.Records {
		if !missing[record.Name] {
			kept.Records = append(kept.Records, record.without(missing))
		}
	}
	kept.Style = ui.Style.without(missing)

	// Point each property at what is left of its record.
	records := append([]*Record{kept.Style}, kept.Records...)
	for _, e := range kept.Elements {
		pointInto(records, e.Shared)
		pointInto(records, e.Own)
	}
	for _, record := range records {
		pointInto(records, record.Properties)
	}

	// Leave out the choices nothing left takes.
	used := map[*Choice]bool{}
	for _, e := range kept.Elements {
		markChoices(used, e.Properties())
	}
	for _, record := range records {
		markChoices(used, record.Properties)
	}
	kept.Choices = filter(ui.Choices, func(c *Choice) bool { return used[c] || c.Name == "GradientShape" })
	return &kept
}

// pointInto points each of properties that holds or lists a record at the one of
// records with its name. It replaces the property, which other libraries share.
func pointInto(records []*Record, properties []*Property) {
	for i, p := range properties {
		if p.Record == nil {
			continue
		}
		for _, record := range records {
			if record.Name == p.Record.Name {
				properties[i] = new(*p)
				properties[i].Record = record
			}
		}
	}
}

// markChoices marks the choices properties take.
func markChoices(used map[*Choice]bool, properties []*Property) {
	for _, p := range properties {
		if p.Choice != nil {
			used[p.Choice] = true
		}
	}
}
