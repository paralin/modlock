package emit

import (
	"fmt"
	"slices"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/paralin/modlock/src/wasm/sdk"
	"github.com/pkg/errors"
)

// cppWords maps the type of a word to the C++ type that holds it. A number is
// absent when the line lacks the word or holds something else there.
var cppWords = map[string]string{
	"string": "std::string_view", "uint32": "std::optional<uint32_t>", "int32": "std::optional<int32_t>",
	"enum": "std::optional<uint32_t>",
}

// reportFuncs returns the template functions of the files that hold reports.
func reportFuncs(s *schema.Schema) template.FuncMap {
	return template.FuncMap{
		"rule":     func(f *schema.Field) *schema.EnumValue { return s.Rule(int32(f.Prop.GetRule())) },
		"add":      func(a, b int) int { return a + b },
		"encoded":  func(f *schema.Field) bool { return f.Prop.GetAs() == sdk.Prop_BASE64URL },
		"words":    func(r *schema.Report) int { return len(r.Message.Fields) + 2 },
		"required": requiredWords,
		"cppword":  cppWord,
		"nested":   func() []*schema.Message { return nestedReports(s) },
		"last":     func(i int, fields []*schema.Field) bool { return i == len(fields)-1 },
		"tstype":   tsWord, "tscase": tsCase, "tsguard": tsGuard(s), "tsvalue": tsValue, "tsline": tsLine,
		"tstag": tsTag, "framed": isFramed,
		"omits": func(r *schema.Report) bool { return requiredWords(r) != len(r.Message.Fields)+2 },
		"maxof": func(message, field string) (uint32, error) { return maxOfWord(s, message, field) },
		"lineof": func(name string) (uint32, error) {
			r, err := reportNamed(s, name)
			return r.GetLine(), err
		},
		"commandof": func(name string) (string, error) {
			r, err := reportNamed(s, name)
			return r.GetCommand(), err
		},
		"tsunions": func() []*schema.Message { return unionReports(s) },
		"tsframe": func() (string, error) {
			// Find the one case that holds steps of its own.
			for _, m := range unionReports(s) {
				for _, f := range m.Fields {
					if isFramed(f) {
						return tsTag(f, "", false)
					}
				}
			}
			return "", errors.New("no input is sent in steps")
		},
	}
}

// reportNamed returns the report named name.
func reportNamed(s *schema.Schema, name string) (*sdk.Report, error) {
	for _, r := range s.Reports {
		if r.Name == name {
			return r.Report, nil
		}
	}
	return nil, errors.Errorf("there is no report %s", name)
}

// maxOfWord returns the bound of a field of a message the reports hold.
func maxOfWord(s *schema.Schema, message, field string) (uint32, error) {
	// Look in each report's words, then in the cases of the unions they hold.
	var held []*schema.Message
	for _, r := range s.Reports {
		held = append(held, r.Message)
	}
	for _, m := range unionReports(s) {
		for _, f := range m.Fields {
			if f.Message != nil {
				held = append(held, f.Message)
			}
		}
	}
	for _, m := range held {
		if m.Name == message && m.Field(field) != nil {
			return m.Field(field).Prop.GetMax(), nil
		}
	}
	return 0, errors.Errorf("no report holds %s.%s", message, field)
}

// requiredWords returns the fewest words a command of r has, its own name and the
// mod's included.
func requiredWords(r *schema.Report) int {
	words := 2
	for _, f := range r.Message.Fields {
		if !f.Prop.GetOmit() {
			words++
		}
	}
	return words
}

// cppWord returns the C++ type of the words of f.
func cppWord(f *schema.Field) (string, error) {
	// A value's own grammar stays with the control that reads it.
	typ := cppWords[f.Kind]
	switch {
	case f.Message != nil && f.Message.IsUnion():
		typ = "std::string_view"
	case f.Message != nil:
		typ = f.Message.Name
	}
	if typ == "" {
		return "", errors.Errorf("a report has no C++ word for %s %s", f.Kind, f.Name)
	}
	if f.Repeated {
		return "std::vector<" + typ + ">", nil
	}
	return typ, nil
}

// nestedReports returns the messages that stand for several words of a report,
// each after those it holds.
func nestedReports(s *schema.Schema) []*schema.Message {
	// Walk each report depth first, so C++ sees a struct before its use.
	var nested []*schema.Message
	seen := map[*schema.Message]bool{}
	var add func(m *schema.Message)
	add = func(m *schema.Message) {
		for _, f := range m.Fields {
			if f.Message != nil && !f.Message.IsUnion() && !seen[f.Message] {
				seen[f.Message] = true
				add(f.Message)
				nested = append(nested, f.Message)
			}
		}
	}
	for _, r := range s.Reports {
		add(r.Message)
	}
	return nested
}

// unionReports returns the unions a report's word holds, each after those it
// holds.
func unionReports(s *schema.Schema) []*schema.Message {
	// Walk each report depth first, since a plain message may hold a union.
	var unions []*schema.Message
	seen := map[*schema.Message]bool{}
	var add func(m *schema.Message)
	add = func(m *schema.Message) {
		if seen[m] {
			return
		}
		seen[m] = true
		for _, f := range m.Fields {
			if f.Message != nil {
				add(f.Message)
			}
		}
		if m.IsUnion() {
			unions = append(unions, m)
		}
	}
	for _, r := range s.Reports {
		add(r.Message)
	}
	return unions
}

// tsWord returns the TypeScript type of f, a word of a report. A group of words is
// a tuple, since the command holds them by place.
func tsWord(f *schema.Field) string {
	// Spell the type of one.
	typ := ""
	switch m := f.Message; {
	case f.Enum != nil:
		typ = f.Enum.Name
	case m != nil && m.IsUnion():
		typ = m.Name
	case m != nil:
		members := make([]string, len(m.Fields))
		for i, each := range m.Fields {
			members[i] = tsWord(each)
		}
		typ = "readonly [" + strings.Join(members, ", ") + "]"
	case f.Kind == "bytes":
		typ = "readonly number[]"
	default:
		typ = lang.TypeScript.Scalar(f.Kind)
	}

	// List it.
	if !f.Repeated {
		return typ
	}
	if strings.Contains(typ, " ") {
		typ = "(" + typ + ")"
	}
	return "readonly " + typ + "[]"
}

// tsCase returns the TypeScript type of the case f of a union, which names the
// parts of its message.
func tsCase(f *schema.Field) string {
	head := "{ readonly case: '" + lang.LowerCamel(f.Name) + "'"
	switch m := f.Message; {
	case m == nil:
		return head + "; readonly value: " + tsWord(f) + " }"
	case m.IsEmpty():
		return head + " }"
	default:
		members := make([]string, len(m.Fields))
		for i, each := range m.Fields {
			members[i] = "readonly " + lang.LowerCamel(each.Name) + ": " + tsWord(each)
		}
		return head + "; readonly value: { " + strings.Join(members, "; ") + " } }"
	}
}

// isFramed reports whether f, a case of a union, holds a union of its own: the
// steps of a value too long for one report. A mod never hears a step, so the value
// has no such case and its own writer sends them.
func isFramed(f *schema.Field) bool {
	return f.Message != nil && slices.ContainsFunc(f.Message.Fields, (*schema.Field).IsUnion)
}

// tsWords returns the expressions that write the words of m. They are read from the
// tuple value, or from variables of their names when value is empty.
func tsWords(m *schema.Message, value string) []string {
	var words []string
	for i, f := range m.Fields {
		at := fmt.Sprintf("%s[%d]", value, i)
		if value == "" {
			at = lang.LowerCamel(f.Name)
		}
		switch {
		case f.Repeated:
			// Each entry of a list ends the line with words of its own; skip a
			// box whose name cannot join a console command.
			words = append(words, at+".filter((each) => isCommandWord(each[0])).map((each) => "+strings.Replace(tsJoin(tsWords(f.Message, "each"), " "), "`", "` ", 1)+").join('')")
		case f.Message != nil && !f.Message.IsUnion():
			words = append(words, tsWords(f.Message, at)...)
		default:
			words = append(words, tsValue(f, at))
		}
	}
	return words
}

// tsValue returns the expression that writes value, a value of f, as part of a
// command.
func tsValue(f *schema.Field, value string) string {
	switch {
	case f.Message != nil && f.Message.IsUnion():
		return "write" + f.Message.Name + "(" + value + ")"
	case f.Kind == "bytes":
		return "base64Url(" + value + ")"
	case f.Prop.GetAs() == sdk.Prop_BASE64URL:
		return fmt.Sprintf("base64Url(utf8(%s, %d))", value, f.Prop.GetMax())
	case f.Prop.Least != nil && f.Prop.Most != nil:
		return fmt.Sprintf("Math.max(%s, Math.min(%s, finite(%s)))", number(f.Prop.GetLeast()), number(f.Prop.GetMost()), value)
	case f.Kind == "bool":
		return "(" + value + " ? '1' : '0')"
	case f.Kind == "double":
		return "finite(" + value + ")"
	case f.Kind == "uint32", f.Kind == "int32":
		return "Math.trunc(finite(" + value + "))"
	}
	return value
}

// tsLine returns the expression that writes a command of r without the word it may
// omit.
func tsLine(r *schema.Report) string {
	// Start with the command and the mod.
	words := []string{"'" + r.GetCommand() + "'"}
	if !r.GetEveryMod() {
		words = append(words, "mod")
	}

	// Add each word, and a list's entries without the space they start with.
	list := ""
	for i, word := range tsWords(r.Message, "") {
		if strings.Contains(word, ".map((each)") {
			list = "${" + word + "}`"
			continue
		}
		if fields := r.Message.Fields; i < len(fields) && fields[i].Prop.GetOmit() {
			continue
		}
		words = append(words, word)
	}
	line := tsJoin(words, " ")
	if list != "" {
		line = strings.TrimSuffix(line, "`") + list
	}
	return line
}

// tsTag returns the expression that writes the case f of a union, whose parts a
// colon separates. It reads the case's value from the variable value, or the parts
// of its message from variables of their names when value is empty. Held marks a
// value that a protobuf message holds.
func tsTag(f *schema.Field, value string, held bool) (string, error) {
	// Start with the tag, then the value itself or the parts of a message.
	var parts []string
	if tag := f.Prop.GetTag(); tag != "" {
		parts = append(parts, "'"+tag+"'")
	}
	if f.Message == nil {
		return tsJoin(append(parts, tsValue(f, value)), ":"), nil
	}
	for _, each := range f.Message.Fields {
		at := lang.LowerCamel(each.Name)
		if value != "" {
			at = value + "." + at
		}
		if held {
			at = orAbsent(each, at)
		}
		if !each.Repeated {
			parts = append(parts, tsValue(each, at))
			continue
		}

		// A list ends the word, and is left out beside a phase it does not go with.
		phase := f.Message.Fields[0]
		if phase.Enum == nil {
			return "", errors.Errorf("%s.%s goes with no phase", f.Message.Name, each.Name)
		}
		with := make([]string, len(each.Prop.GetWith()))
		for i, name := range each.Prop.GetWith() {
			if !slices.Contains(phase.Enum.Names(strings.ToUpper), name) {
				return "", errors.Errorf("there is no %s %s", phase.Enum.Name, name)
			}
			with[i] = fmt.Sprintf("%s.%s === %s.%s", value, lang.LowerCamel(phase.Name), phase.Enum.Name, name)
		}
		return fmt.Sprintf("%s +\n        (%s\n          ? `:${%s.map(finite).join(',')}`\n          : '')",
			tsJoin(parts, ":"), strings.Join(with, " || "), at), nil
	}
	return tsJoin(parts, ":"), nil
}

// orAbsent returns the expression that reads f at at from a protobuf message, which
// leaves out an unset part. A number's writer takes an absent one as it is.
func orAbsent(f *schema.Field, at string) string {
	switch {
	case f.Repeated:
		return "(" + at + " ?? [])"
	case f.Enum != nil:
		return "(" + at + " ?? 0)"
	case f.Kind == "string":
		return "(" + at + " ?? '')"
	}
	return at
}

// tsJoin returns the template string that joins parts with separator.
func tsJoin(parts []string, separator string) string {
	// One part that is text already needs no template.
	if len(parts) == 1 {
		switch part := parts[0]; {
		case strings.HasPrefix(part, "("):
			return part[1 : len(part)-1]
		case strings.HasPrefix(part, "'"), strings.HasPrefix(part, "base64Url("), strings.HasPrefix(part, "write"):
			return part
		}
	}

	// Join the others.
	var b strings.Builder
	for i, part := range parts {
		if i != 0 {
			b.WriteString(separator)
		}
		if strings.HasPrefix(part, "'") {
			b.WriteString(strings.Trim(part, "'"))
			continue
		}
		if strings.HasPrefix(part, "(") {
			part = part[1 : len(part)-1]
		}
		b.WriteString("${" + part + "}")
	}
	return "`" + b.String() + "`"
}

// tsGuard returns the function that lists the conditions on which a writer
// refuses a report's words.
func tsGuard(s *schema.Schema) func(*schema.Report) []string {
	return func(r *schema.Report) []string {
		if !r.GetRefuses() {
			if !r.GetEveryMod() {
				return []string{"!isCommandWord(mod)"}
			}
			return nil
		}
		refused := []string{"!isModSlug(mod)"}
		for _, f := range r.Message.Fields {
			name := lang.LowerCamel(f.Name)
			if rule := s.Rule(int32(f.Prop.GetRule())); rule != nil {
				refused = append(refused, "!"+ruleName(rule)+"("+name+")")
			}
			// A cut that passes the bound shows a value too long to send.
			if f.Prop.GetMax() != 0 && f.Prop.GetOver() == sdk.Prop_REFUSE {
				refused = append(refused, fmt.Sprintf("utf8(%s, %d).length > %d", name, f.Prop.GetMax()+4, f.Prop.GetMax()))
			}
		}
		return refused
	}
}
