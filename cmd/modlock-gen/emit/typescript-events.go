package emit

import (
	"maps"
	"slices"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
)

// writeTypeScriptEvents returns js/src/events.gen.ts: the subscriptions of the
// TypeScript library.
func writeTypeScriptEvents(s *schema.Schema) ([]byte, error) {
	return render("events.ts.tmpl", typeScriptEventFuncs(s), s)
}

// writeTypeScriptHandlers returns js/src/handlers.gen.ts: the registered handlers
// and the delivery of each event to them.
func writeTypeScriptHandlers(s *schema.Schema) ([]byte, error) {
	return render("handlers.ts.tmpl", typeScriptEventFuncs(s), s)
}

// typeScriptEventFuncs returns the template functions of the TypeScript library's
// events.
func typeScriptEventFuncs(s *schema.Schema) template.FuncMap {
	// Name the types the handlers use, and those the delivery adds.
	w := newTypeScript()
	events := offered(s)
	types, requests := map[string]bool{}, map[string]bool{}
	for _, e := range events {
		requests[e.Request.Name] = true
		if len(e.Fields) == 0 {
			types[e.Request.Name] = true
		}
		if e.Answered() {
			types[e.Response.Name] = true
		}
		for _, f := range e.Fields {
			if f.Class != nil {
				types[f.Class.Name] = true
			}
		}
	}
	maps.Copy(requests, types)

	// Share the rest with the other libraries.
	funcs := eventFuncs(events, lang.LowerCamel)
	maps.Copy(funcs, template.FuncMap{
		"typ":       w.typ,
		"list":      func(e *schema.Event) string { return lang.LowerCamel(e.Subscription) + "Handlers" },
		"types":     func() []string { return slices.Sorted(maps.Keys(types)) },
		"requests":  func() []string { return slices.Sorted(maps.Keys(requests)) },
		"handler":   w.handler,
		"arguments": typeScriptArguments,
		"around":    func() []*schema.Event { return around(s) },
		"collected": func(e *schema.Event, changed ...string) string {
			var members []string
			for _, name := range collected(e, changed) {
				member := lang.LowerCamel(name)
				if name == stopped(e) {
					member += ": false"
				}
				members = append(members, member)
			}
			return braced(members)
		},
	})
	return funcs
}

// handler returns the TypeScript type of a handler of e.
func (w *typeScript) handler(e *schema.Event) string {
	// A handler takes the event whole, and may answer it.
	if len(e.Fields) == 0 {
		answer := "void"
		if e.Answered() {
			answer = e.Response.Name + " | void"
		}
		return "(" + e.Event.GetParameter() + ": " + e.Request.Name + ") => " + answer
	}

	// Or it takes some of its fields, a failure as text or nothing.
	params := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		typ := w.typ(f)
		switch {
		case f == e.Failure:
			typ += " | undefined"
		case f.Repeated:
			typ = "readonly " + typ
		}
		params[i] = lang.LowerCamel(f.Name) + ": " + typ
	}
	return "(" + strings.Join(params, ", ") + ") => void"
}

// typeScriptArguments returns the arguments a TypeScript handler of e takes.
func typeScriptArguments(e *schema.Event) string {
	if len(e.Fields) == 0 {
		return "event"
	}
	arguments := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		arguments[i] = "event." + lang.LowerCamel(f.Name)
		if f == e.Failure {
			arguments[i] += " || undefined"
		}
	}
	return strings.Join(arguments, ", ")
}
