package main

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// camel returns a schema name in UpperCamel form: max_health becomes
// MaxHealth.
func camel(name string) string {
	var b strings.Builder
	upper := true
	for _, r := range name {
		switch {
		case r == '_':
			upper = true
		case upper:
			b.WriteRune(unicode.ToUpper(r))
			upper = false
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// lowerCamel returns a schema or method name in lowerCamel form: max_health
// and MaxHealth become maxHealth.
func lowerCamel(name string) string {
	name = camel(name)
	if name == "" {
		return ""
	}
	return strings.ToLower(name[:1]) + name[1:]
}

// upperSnake returns an UpperCamel name in UPPER_SNAKE form.
func upperSnake(name string) string {
	var b strings.Builder
	for i, r := range name {
		if i != 0 && unicode.IsUpper(r) {
			b.WriteByte('_')
		}
		b.WriteRune(unicode.ToUpper(r))
	}
	return b.String()
}

// rename replaces the leading word of doc, the schema's name for what it
// describes, with the name a language gives it.
func rename(doc, from, to string) string {
	if rest, ok := strings.CutPrefix(doc, from); ok && (rest == "" || rest[0] == ' ') {
		return to + rest
	}
	return doc
}

// constructorDoc returns the comment of the of constructor each script library
// gives an output message.
func constructorDoc(m *message) string {
	return "of returns " + article(m.name) + " with fields, each field left out taking the\n" +
		"value it has when the host's message omits it."
}

// writeComment writes each line of text at indent behind the language's line
// comment marker.
func writeComment(out *bytes.Buffer, indent, marker, text string) {
	// An empty text writes nothing.
	if text == "" {
		return
	}

	// Mark each line, keeping blank lines free of trailing spaces.
	for line := range strings.SplitSeq(text, "\n") {
		if line == "" {
			fmt.Fprintf(out, "%s%s\n", indent, marker)
			continue
		}
		fmt.Fprintf(out, "%s%s %s\n", indent, marker, line)
	}
}

// article returns name after the indefinite article it takes.
func article(name string) string {
	if strings.ContainsRune("AEIOU", rune(name[0])) {
		return "an " + name
	}
	return "a " + name
}

// fieldDoc returns doc, a comment in m, with the schema's names of m's fields
// in their TypeScript form.
func fieldDoc(m *message, doc string) string {
	for _, f := range m.fields {
		doc = regexp.MustCompile(`\b`+camel(f.name)+`\b`).ReplaceAllString(doc, lowerCamel(f.name))
	}
	return doc
}
