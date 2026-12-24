package lang

import (
	"strings"
	"unicode"
)

// Camel returns a snake_case or lowerCamel name in UpperCamel form: max_health
// becomes MaxHealth.
func Camel(name string) string {
	// Capitalize the first letter of each word and drop the underscores.
	var b strings.Builder
	upper := true
	for _, r := range name {
		if r == '_' {
			upper = true
			continue
		}
		if upper {
			r = unicode.ToUpper(r)
		}
		b.WriteRune(r)
		upper = false
	}
	return b.String()
}

// LowerCamel returns a snake_case or UpperCamel name in lowerCamel form:
// max_health and MaxHealth become maxHealth.
func LowerCamel(name string) string {
	name = Camel(name)
	if name == "" {
		return ""
	}
	return strings.ToLower(name[:1]) + name[1:]
}

// Snake returns a lowerCamel or UpperCamel name in snake_case.
func Snake(name string) string {
	var b strings.Builder
	for i, r := range Camel(name) {
		if i != 0 && unicode.IsUpper(r) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// Article returns name after the indefinite article it takes.
func Article(name string) string {
	if strings.ContainsRune("AEIOU", rune(name[0])) {
		return "an " + name
	}
	return "a " + name
}

// Quote returns each of names between quote marks.
func Quote(quote string, names []string) []string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = quote + name + quote
	}
	return quoted
}
