package emit

import (
	"slices"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/paralin/modlock/src/wasm/sdk"
)

// flag is a field of StartResult with the events it asks the host for.
type flag struct {
	// Field is the field.
	Field *schema.Field
	// Events are the events it asks for, in the schema's order.
	Events []*schema.Event
}

// flagsOf returns the flags that ask for one of events, in the schema's order.
func flagsOf(events []*schema.Event) []*flag {
	var flags []*flag
	byField := map[*schema.Field]*flag{}
	for _, e := range events {
		if e.Flags == nil {
			continue
		}

		// Start a flag at the first event it asks for.
		f := byField[e.Flags]
		if f == nil {
			f = &flag{Field: e.Flags}
			byField[e.Flags] = f
			flags = append(flags, f)
		}
		f.Events = append(f.Events, e)
	}
	return flags
}

// subscribed returns the events of s that keep accepts among those a mod can
// subscribe to.
func subscribed(s *schema.Schema, keep func(*schema.Event) bool) []*schema.Event {
	var events []*schema.Event
	for _, e := range s.Events {
		if e.Subscription != "" && keep(e) {
			events = append(events, e)
		}
	}
	return events
}

// eventFuncs returns the template functions of a library that offers events, whose
// comments spell names as spell does.
func eventFuncs(events []*schema.Event, spell func(string) string) template.FuncMap {
	return template.FuncMap{
		"named":    func() []*schema.Event { return events },
		"flags":    func() []*flag { return flagsOf(events) },
		"replaces": replaces,
		"reflow":   func(text string) string { return lang.Reflow(columns, text) },
		"spelling": func() func(string) string { return spell },
	}
}

// replaces returns whether an answer to e changes the event the next handler sees.
func replaces(e *schema.Event) bool {
	return slices.ContainsFunc(e.Response.Fields, func(f *schema.Field) bool { return f.Answer == sdk.Answer_REPLACES })
}

// around returns the events a script library works around itself.
func around(s *schema.Schema) []*schema.Event {
	return slices.DeleteFunc(slices.Clone(s.Events), func(e *schema.Event) bool { return !e.Event.GetAround() })
}

// stopped returns the field an answer to e must hold as false when no handler set
// it, or an empty string when the answer may omit it.
func stopped(e *schema.Event) string {
	for _, f := range e.Response.Fields {
		if f.Answer == sdk.Answer_STOPS && !f.Optional {
			return f.Name
		}
	}
	return ""
}

// collected returns the fields of the answer to e that a delivery ends with: the
// one stopped names, the entries it collected, and changed.
func collected(e *schema.Event, changed []string) []string {
	var names []string
	if name := stopped(e); name != "" {
		names = append(names, name)
	}
	for _, f := range e.Response.Fields {
		if f.Answer == sdk.Answer_COLLECTS {
			names = append(names, f.Name)
		}
	}
	return append(names, changed...)
}

// braced returns members as a record in TypeScript or Luau.
func braced(members []string) string {
	if len(members) == 0 {
		return "{}"
	}
	return "{ " + strings.Join(members, ", ") + " }"
}

// writeGoEvents returns mod/events.gen.go: the subscriptions of the Go library and
// the delivery of each event to them.
func writeGoEvents(s *schema.Schema) ([]byte, error) {
	// Go offers every event a mod can subscribe to, those only it has included.
	funcs := eventFuncs(subscribed(s, func(*schema.Event) bool { return true }), lang.Camel)
	funcs["field"] = func(e *schema.Event) string { return lang.LowerCamel(e.Subscription) }
	funcs["handler"] = goHandler
	funcs["arguments"] = goArguments
	return renderGo("events.go.tmpl", funcs, s)
}

// goHandler returns the Go type of a handler of e.
func goHandler(e *schema.Event) string {
	// A handler takes the event whole, and may answer it.
	if len(e.Fields) == 0 {
		answer := ""
		if e.Answered() {
			answer = " *" + e.Response.Name
		}
		return "func(" + goName(e.Event.GetParameter()) + " *" + e.Request.Name + ")" + answer
	}

	// Or it takes some of its fields, a failure as an error.
	params := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		params[i] = goName(f.Name) + " " + goType(f)
		if f == e.Failure {
			params[i] = "err error"
		}
	}
	return "func(" + strings.Join(params, ", ") + ")"
}

// goArguments returns the arguments a handler of e's fields takes.
func goArguments(e *schema.Event) string {
	arguments := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		value := "event.Get" + lang.Camel(f.Name) + "()"
		switch {
		case f == e.Failure:
			value = "errorOf(" + value + ")"
		case f.Class != nil:
			value = f.Class.Name + "Of(" + value + ")"
		}
		arguments[i] = value
	}
	return strings.Join(arguments, ", ")
}

// offered returns the events every library lets a mod subscribe to.
func offered(s *schema.Schema) []*schema.Event {
	return subscribed(s, (*schema.Event).Offered)
}
