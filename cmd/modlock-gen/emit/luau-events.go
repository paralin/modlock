package emit

import (
	"maps"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
)

// luauEventFuncs returns the template functions of the Luau library's events.
func luauEventFuncs(s *schema.Schema, w *luau) template.FuncMap {
	funcs := eventFuncs(offered(s), lang.LowerCamel)
	maps.Copy(funcs, template.FuncMap{
		"around":    func() []*schema.Event { return around(s) },
		"handler":   w.handler,
		"arguments": luauArguments,
		"collected": func(e *schema.Event, changed ...string) string {
			var members []string
			for _, name := range collected(e, changed) {
				name = lang.LowerCamel(name)
				value := name
				if name == lang.LowerCamel(stopped(e)) {
					value = "false"
				}
				members = append(members, name+" = "+value)
			}
			return braced(members)
		},
	})
	return funcs
}

// handler returns the Luau type of a handler of e.
func (w *luau) handler(e *schema.Event) string {
	// A handler takes the event whole, and may answer it.
	if len(e.Fields) == 0 {
		answer := "()"
		if e.Answered() {
			answer = e.Response.Name + "?"
		}
		return "(" + e.Event.GetParameter() + ": " + e.Request.Name + ") -> " + answer
	}

	// Or it takes some of its fields, a failure as text or nil.
	params := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		params[i] = lang.LowerCamel(f.Name) + ": " + w.typ(f)
		if f == e.Failure {
			params[i] += "?"
		}
	}
	return "(" + strings.Join(params, ", ") + ") -> ()"
}

// luauArguments returns the arguments a Luau handler of e takes.
func luauArguments(e *schema.Event) string {
	if len(e.Fields) == 0 {
		return "event"
	}
	arguments := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		value := "event." + lang.LowerCamel(f.Name)
		if f == e.Failure {
			value = "if " + value + " ~= \"\" then " + value + " else nil"
		}
		arguments[i] = value
	}
	return strings.Join(arguments, ", ")
}
