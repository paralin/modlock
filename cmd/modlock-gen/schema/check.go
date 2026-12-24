package schema

import (
	"slices"
	"strings"

	"github.com/paralin/modlock/src/wasm/sdk"
	"github.com/pkg/errors"
)

// textKinds are the field types that hold text or bytes.
var textKinds = []string{"string", "bytes"}

// check refuses options that contradict the declarations they annotate: a call
// nobody classified, an event that names a field it lacks, or a bound its field's
// type cannot have. Events are the Mod methods, and result is StartResult.
func (s *Schema) check(events []*Method, result *Message) error {
	// Check both directions of the boundary.
	for _, m := range s.Methods {
		if err := checkCall(m); err != nil {
			return errors.Wrapf(err, "call %s", m.Name)
		}
	}
	if err := checkClasses(s.Classes, s.Methods); err != nil {
		return err
	}
	if err := checkEvents(events, result); err != nil {
		return err
	}

	// Check the fields of every message, then the tables and the reports, which
	// only the generator reads.
	for _, m := range s.Messages {
		for _, f := range m.Fields {
			if err := checkField(f, events); err != nil {
				return errors.Wrapf(err, "field %s.%s", m.Name, f.Name)
			}
		}
	}
	for name, e := range s.Tables {
		if e.Table != nil {
			if err := checkTable(e); err != nil {
				return errors.Wrapf(err, "table %s", name)
			}
		}
	}
	return checkReports(s.Reports)
}

// checkCall refuses a call without a part, or whose reach does not match what its
// request names. The host limits a mod by the reach alone, so a missing or wrong
// one would let a mod affect players it does not serve.
func checkCall(m *Method) error {
	// Every call has a part.
	if m.Call.GetPart() == sdk.Call_PART_NONE {
		return errors.New("needs a part")
	}

	// A call that changes nothing affects nobody.
	reach := m.Call.GetReach()
	if m.ReadOnly {
		if reach != sdk.Call_REACH_UNKNOWN || m.Call.GetKeepsPawns() {
			return errors.New("changes nothing, so it takes neither a reach nor keeps_pawns")
		}
		return nil
	}

	// Any other names whom it affects, as its request does.
	named := m.Request.Field("player") != nil || m.Request.Field("players") != nil
	switch {
	case reach == sdk.Call_REACH_UNKNOWN:
		return errors.New("changes something, so it needs a reach")
	case reach == sdk.Call_PLAYERS && !named:
		return errors.New("reaches players, but its request has no player or players")
	case (reach == sdk.Call_WORLD || reach == sdk.Call_MOD) && named:
		return errors.Errorf("names players, so its reach is not %s", reach)
	}
	return nil
}

// checkClasses refuses a class table entry that names a missing or deprecated
// Host method.
func checkClasses(classes []*Class, methods []*Method) error {
	// Index the Host methods by name.
	byName := map[string]*Method{}
	for _, m := range methods {
		byName[m.Name] = m
	}

	// Refuse any class table method that is missing or deprecated.
	for _, c := range classes {
		for _, name := range slices.Concat(c.Methods, c.Makes) {
			m := byName[name]
			if m == nil {
				return errors.Errorf("class %s: no Host method %s", c.Name, name)
			}
			if m.Deprecated {
				return errors.Errorf("class %s: Host method %s is deprecated", c.Name, name)
			}
		}
	}
	return nil
}

// checkEvents refuses an event whose options name a field it lacks, and a flag of
// result that no event asks with.
func checkEvents(events []*Method, result *Message) error {
	asked := map[string]bool{}
	for _, m := range events {
		if err := checkEvent(m, result); err != nil {
			return errors.Wrapf(err, "event %s", m.Name)
		}
		asked[m.Event.GetFlag()] = true
	}

	// The library asks for frames itself, and for modifier events by name.
	for _, f := range result.Fields {
		if f.Kind == "bool" && f.Name != "frames" && !asked[f.Name] {
			return errors.Errorf("no event has the flag %s", f.Name)
		}
	}
	return nil
}

// checkEvent refuses an event whose options do not fit its message.
func checkEvent(m *Method, result *Message) error {
	// Say what a handler takes: the event under a name, or its fields.
	e := m.Event
	switch {
	case e == nil:
		return errors.New("needs the event option")
	case e.GetName() != "" && (e.GetParameter() == "") == (len(e.GetFields()) == 0):
		return errors.New("needs either a parameter or the fields a handler takes")
	case e.GetLater() && !e.GetAround() && len(e.GetOnly()) == 0:
		return errors.New("runs later, which a script library arranges itself, so it needs around")
	}

	// Find each field it names.
	names := slices.Clone(e.GetFields())
	for _, name := range []string{e.GetKey(), e.GetFailure()} {
		if name != "" {
			names = append(names, name)
		}
	}
	for _, name := range names {
		if m.Request.Field(name) == nil {
			return errors.Errorf("%s has no field %s", m.Request.Name, name)
		}
	}
	if name := e.GetFailure(); name != "" && !slices.Contains(e.GetFields(), name) {
		return errors.Errorf("a handler does not take the failure %s", name)
	}
	if flag := e.GetFlag(); flag != "" && (result.Field(flag) == nil || result.Field(flag).Kind != "bool") {
		return errors.Errorf("%s has no flag %s", result.Name, flag)
	}
	return nil
}

// checkField refuses a bound or a form that the type of f cannot have.
func checkField(f *Field, events []*Method) error {
	// Text has a form, a rule and a size.
	p := f.Prop
	text := slices.Contains(textKinds, f.Kind) || f.Message != nil && f.Message.MapEntry
	switch {
	case !text && (p.GetRule() != sdk.Rule_RULE_NONE || p.GetMax() != 0 || p.GetAs() == sdk.Prop_HERO || p.GetAs() == sdk.Prop_BASE64URL):
		return errors.New("only text has a rule, a max or such a form")
	case p.GetAs() == sdk.Prop_BUTTONS && f.Kind != "uint64":
		return errors.New("buttons are a uint64")
	case p.GetCount() != 0 && !f.Repeated:
		return errors.New("only a repeated field has a count")
	case (p.Least != nil || p.Most != nil) && (text || f.Kind == "bool" || f.Message != nil && !f.Repeated):
		return errors.New("only a number or a list has a least and a most")
	case p.GetSlots() != "" && (f.Kind != "int32" || !f.Repeated):
		return errors.New("slots are a list of int32")
	case f.Answer == sdk.Answer_STOPS && f.Kind != "bool", f.Answer == sdk.Answer_COLLECTS && !f.Repeated:
		return errors.Errorf("cannot answer with %s", f.Answer)
	}

	// A root's field names the event that answers it.
	name := f.Root.GetEvent()
	if name != "" && !slices.ContainsFunc(events, func(m *Method) bool { return m.Name == name }) {
		return errors.Errorf("no event %s answers it", name)
	}
	return nil
}

// checkTable refuses an entry that holds nothing.
func checkTable(e *Enum) error {
	for _, v := range e.Values {
		if v.Token.GetValue() == nil {
			return errors.Errorf("%s holds no value", v.Name)
		}
	}
	return nil
}

// checkReports refuses two reports with one command. The host tells commands apart
// by the first word of a line.
func checkReports(reports []*Report) error {
	commands := map[string]bool{}
	for _, r := range reports {
		if commands[r.GetCommand()] || strings.ContainsAny(r.GetCommand(), " \t") {
			return errors.Errorf("command %q is not one word of its own", r.GetCommand())
		}
		commands[r.GetCommand()] = true
	}
	return nil
}
