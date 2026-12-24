package emit

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"github.com/paralin/modlock/cmd/modlock-gen/lang"
	"github.com/paralin/modlock/cmd/modlock-gen/schema"
	"github.com/paralin/modlock/src/wasm/sdk"
	"github.com/pkg/errors"
)

// languageTag matches the LANGUAGE form, whose length a rule bounds apart.
const languageTag = `^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?$`

// slug matches the SLUG form.
const slug = `^[a-z0-9]+(-[a-z0-9]+)*$`

// bound is one bound of a field.
type bound struct {
	// Name is the bound's name in CamelCase, such as NodeTextMax.
	Name string
	// Doc says what it bounds.
	Doc string
	// Value is the bound.
	Value string
	// Whole marks a bound that counts something, such as bytes.
	Whole bool
}

// rulesOf returns the rules side checks.
func rulesOf(s *schema.Schema, side sdk.Side) []*schema.EnumValue {
	var rules []*schema.EnumValue
	for _, rule := range s.Rules {
		if slices.Contains(rule.Shape.GetSides(), side) {
			rules = append(rules, rule)
		}
	}
	return rules
}

// ruleName returns the name of the check of rule, such as isNodeId.
func ruleName(rule *schema.EnumValue) string {
	return "is" + lang.Camel(rule.Short)
}

// ruleDoc returns the comment of the check name of rule.
func ruleDoc(rule *schema.EnumValue, name string, width int) string {
	return lang.Reflow(width, rule.DocAs(name+" reports whether text"))
}

// maxOf returns the most bytes of the word of shape on side, or zero for a word
// without a bound.
func maxOf(shape *sdk.Shape, side sdk.Side) uint32 {
	if side == sdk.Side_RENDERER && shape.RendererMax != nil {
		return shape.GetRendererMax()
	}
	return shape.GetMax()
}

// wordPattern returns the regular expression of the names a word of shape matches
// on side, between ^ and $.
func wordPattern(shape *sdk.Shape, side sdk.Side) string {
	// Place the hyphen last, where a class reads it as itself.
	extra := shape.GetExtra()
	if strings.Contains(extra, "-") {
		extra = strings.ReplaceAll(extra, "-", "") + "-"
	}
	class := "[\\w" + extra + "]"
	if extra == "" {
		class = "\\w"
	}
	count := "+"
	if most := maxOf(shape, side); most != 0 {
		count = "{1," + strconv.Itoa(int(most)) + "}"
	}

	// A path's suffix ends its last segment, and the segments match alone.
	if shape.GetForm() == sdk.Shape_PATH {
		return "^" + class + count + "$"
	}
	escape := strings.NewReplacer("{", "\\{", "}", "\\}", ".", "\\.").Replace
	return "^" + escape(shape.GetPrefix()) + class + count + escape(shape.GetSuffix()) + "$"
}

// jsRule returns the JavaScript expression that reports whether text follows rule
// on side.
func jsRule(rule *schema.EnumValue, side sdk.Side) (string, error) {
	shape := rule.Shape
	switch shape.GetForm() {
	case sdk.Shape_WORD:
		return "/" + wordPattern(shape, side) + "/.test(text)", nil
	case sdk.Shape_SEGMENT:
		return "text !== '..' && /" + wordPattern(shape, side) + "/.test(text)", nil
	case sdk.Shape_PATH:
		return fmt.Sprintf("text.endsWith('%s') &&\n    text.split('/').every((part) => part !== '..' && /%s/.test(part))",
			shape.GetSuffix(), wordPattern(shape, side)), nil
	case sdk.Shape_SLUG:
		return "/" + slug + "/.test(text)", nil
	case sdk.Shape_LANGUAGE:
		return fmt.Sprintf("text.length <= %d &&\n    /%s/.test(text)", shape.GetMax(), languageTag), nil
	}
	return "", errors.Errorf("no JavaScript check of %s", rule.Name)
}

// goRule returns the Go expression that reports whether text follows rule.
func goRule(rule *schema.EnumValue) (string, error) {
	pattern := lang.LowerCamel(rule.Short) + "Pattern"
	switch rule.Shape.GetForm() {
	case sdk.Shape_WORD, sdk.Shape_SLUG:
		return pattern + ".MatchString(text)", nil
	case sdk.Shape_LANGUAGE:
		return fmt.Sprintf("len(text) <= %d && %s.MatchString(text)", rule.Shape.GetMax(), pattern), nil
	case sdk.Shape_PATH:
		return fmt.Sprintf("isPath(text, %q, %s)", rule.Shape.GetSuffix(), pattern), nil
	}
	return "", errors.Errorf("no Go check of %s", rule.Name)
}

// goPattern returns the regular expression goRule names.
func goPattern(rule *schema.EnumValue) string {
	switch rule.Shape.GetForm() {
	case sdk.Shape_SLUG:
		return slug
	case sdk.Shape_LANGUAGE:
		return languageTag
	}
	return wordPattern(rule.Shape, sdk.Side_TOOL)
}

// cppRule returns the C++ expression that reports whether text follows rule.
func cppRule(rule *schema.EnumValue) (string, error) {
	shape := rule.Shape
	switch shape.GetForm() {
	case sdk.Shape_WORD:
		// Check the word without what surrounds it.
		word := fmt.Sprintf("detail::IsWord(text, %q, %d)", shape.GetExtra(), shape.GetMax())
		if around := shape.GetPrefix() + shape.GetSuffix(); around != "" {
			return fmt.Sprintf("detail::Unwrap(text, %q, %q) &&\n         %s", shape.GetPrefix(), shape.GetSuffix(), word), nil
		}
		return word, nil
	case sdk.Shape_PATH:
		return fmt.Sprintf("detail::IsPath(text, %q, %q)", shape.GetExtra(), shape.GetSuffix()), nil
	case sdk.Shape_ROOTED:
		roots := make([]string, len(shape.GetRoots()))
		for i, root := range shape.GetRoots() {
			roots[i] = fmt.Sprintf("text.starts_with(%q)", root)
		}
		return strings.Join(roots, " ||\n         "), nil
	}
	return "", errors.Errorf("no C++ check of %s", rule.Name)
}

// boundsOf returns the bounds of the fields of m.
func boundsOf(m *schema.Message) []bound {
	var bounds []bound
	for _, f := range m.Fields {
		// Name each bound for its field.
		add := func(suffix, value string, whole bool, doc string) {
			bounds = append(bounds, bound{Name: lang.Camel(m.Name) + lang.Camel(f.Name) + suffix, Value: value, Whole: whole, Doc: doc})
		}
		field := m.Name + "." + f.Name

		// Bound a value, then a list, then a number.
		if most := f.Prop.GetMax(); most != 0 {
			doc := "bounds " + field + ", in bytes."
			if f.Repeated {
				doc = "bounds each value of " + field + ", in bytes."
			}
			add("Max", strconv.Itoa(int(most)), true, doc)
		}
		if count := f.Prop.GetCount(); count != 0 {
			add("Count", strconv.Itoa(int(count)), true, "is the most entries "+field+" holds.")
		}
		least, most := "is the smallest number "+field+" holds.", "is the largest number "+field+" holds."
		if f.Repeated {
			least = "is the fewest entries " + field + " holds."
		}
		if f.Prop.Least != nil {
			add("Least", number(f.Prop.GetLeast()), f.Repeated || f.Kind != "float", least)
		}
		if f.Prop.Most != nil {
			add("Most", number(f.Prop.GetMost()), f.Kind != "float", most)
		}
	}
	return bounds
}

// number spells value as every language does.
func number(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

// refusalReason returns the parts of a refusal's reason around the name.
func refusalReason(v *schema.EnumValue) ([]string, error) {
	parts := strings.Split(v.Refusal.GetReason(), "{name}")
	if len(parts) != 2 {
		return nil, errors.Errorf("%s needs one {name} in its reason", v.Name)
	}
	return parts, nil
}

// ruleFuncs returns the template functions of the files that hold rules, for
// side and lines of width columns.
func ruleFuncs(s *schema.Schema, side sdk.Side, width int) template.FuncMap {
	return template.FuncMap{
		"rules":    func() []*schema.EnumValue { return rulesOf(s, side) },
		"rulename": ruleName, "ruledoc": func(rule *schema.EnumValue, name string) string { return ruleDoc(rule, name, width) },
		"js": func(rule *schema.EnumValue) (string, error) { return jsRule(rule, side) },
		"go": goRule, "gopattern": goPattern, "cpp": cppRule, "bounds": boundsOf, "number": number, "reason": refusalReason,
		"table":  func(name string) *schema.Enum { return s.Tables[name] },
		"reflow": func(text string) string { return lang.Reflow(width, text) },
		"or":     func(a, b string) string { return cmp.Or(a, b) },
	}
}
