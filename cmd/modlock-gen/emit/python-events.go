package emit

import (
	"maps"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/paralin/modlock/src/wasm/sdk"
)

// pythonEventFuncs returns the template functions of the Python library's events.
func pythonEventFuncs(s *schema.Schema, w *python) template.FuncMap {
	funcs := eventFuncs(offered(s), keep)
	maps.Copy(funcs, template.FuncMap{
		"typ":       w.typ,
		"handler":   w.handler,
		"arguments": pythonArguments,
		"example":   w.example,
		"collected": func(e *schema.Event, changed ...string) string {
			var members []string
			for _, name := range collected(e, changed) {
				value := name
				if name == stopped(e) {
					value = lang.Python.False
				}
				members = append(members, name+"="+value)
			}
			return e.Response.Name + "(" + strings.Join(members, ", ") + ")"
		},
	})
	return funcs
}

// parameters returns the name and the Python type of each argument a handler of e
// takes, a type of the library after prefix.
func (w *python) parameters(e *schema.Event, prefix string) (names, types []string) {
	// A handler takes the event whole.
	if len(e.Fields) == 0 {
		return []string{e.Event.GetParameter()}, []string{prefix + e.Request.Name}
	}

	// Or it takes some of its fields, a failure as text or None.
	for _, f := range e.Fields {
		typ := w.typ(f)
		switch {
		case f == e.Failure:
			typ += " | None"
		case f.Prop.GetAs() == sdk.Prop_BUTTONS:
			typ = prefix + "Buttons"
		case f.Class != nil:
			typ = prefix + typ
		}
		names, types = append(names, f.Name), append(types, typ)
	}
	return names, types
}

// handler returns the Python type of a handler of e.
func (w *python) handler(e *schema.Event) string {
	answer := "object"
	if e.Answered() {
		answer = e.Response.Name + " | None"
	}
	_, types := w.parameters(e, "")
	return "Callable[[" + strings.Join(types, ", ") + "], " + answer + "]"
}

// example returns the paragraph of a subscription's comment that shows a handler
// of e.
func (w *python) example(e *schema.Event) string {
	// Annotate each parameter.
	names, params := w.parameters(e, "modlock.")
	for i, typ := range params {
		params[i] = names[i] + ": " + typ
	}
	answer := "None"
	if e.Answered() {
		answer = "modlock." + e.Response.Name + " | None"
	}

	// Name the event of a keyed subscription.
	key := ""
	if e.Key != nil {
		key = "(\"PARRY_SUCCESS\")"
	}
	return "Annotate the handler's parameters, since a checker and an editor's\n" +
		"completion read their types from there:\n\n" +
		"    @modlock.on_" + e.Subscription + key + "\n" +
		"    def " + e.Subscription + "(" + strings.Join(params, ", ") + ") -> " + answer + ": ..."
}

// pythonArguments returns the arguments a Python handler of e takes.
func pythonArguments(e *schema.Event) string {
	if len(e.Fields) == 0 {
		return "event"
	}
	arguments := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		value := "event." + f.Name
		switch {
		case f == e.Failure:
			value += " or None"
		case f.Prop.GetAs() == sdk.Prop_BUTTONS:
			value = "Buttons(" + value + ")"
		}
		arguments[i] = value
	}
	return strings.Join(arguments, ", ")
}
