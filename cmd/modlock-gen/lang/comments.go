package lang

import "strings"

// Comment returns each line of text behind prefix, an indent and the language's
// comment marker, or nothing for an empty text. A blank line carries no
// trailing space.
func Comment(prefix, text string) string {
	// An empty text has no comment.
	if text == "" {
		return ""
	}

	// Mark each line.
	var b strings.Builder
	for line := range strings.SplitSeq(text, "\n") {
		b.WriteString(strings.TrimRight(prefix+" "+line, " ") + "\n")
	}
	return b.String()
}

// JSDoc returns text as a JSDoc comment at indent, on one line when it fits.
func JSDoc(indent, text string) string {
	if text == "" {
		return ""
	}
	if !strings.Contains(text, "\n") && len(indent)+len(text) <= 72 {
		return indent + "/** " + text + " */\n"
	}
	return indent + "/**\n" + Comment(indent+" *", text) + indent + " */\n"
}

// Docstring returns text as a Python docstring at indent.
func Docstring(indent, text string) string {
	// An empty text has no docstring.
	if text == "" {
		return ""
	}

	// Indent every line after the first, and close a longer text on its own line.
	text = strings.NewReplacer(`\`, `\\`, `"""`, `\"\"\"`).Replace(text)
	first, rest, long := strings.Cut(text, "\n")
	if !long {
		return indent + `"""` + text + `"""` + "\n"
	}
	var b strings.Builder
	b.WriteString(indent + `"""` + first + "\n")
	for line := range strings.SplitSeq(rest, "\n") {
		b.WriteString(strings.TrimRight(indent+line, " ") + "\n")
	}
	return b.String() + indent + `"""` + "\n"
}

// Sentence returns text, such as an input's description, as a sentence ending
// in one mark, a period unless it has one, or empty for blank text.
func Sentence(text string) string {
	text = strings.TrimSpace(text)
	if text == "" || strings.HasSuffix(text, "?") || strings.HasSuffix(text, "!") {
		return text
	}
	return strings.TrimRight(text, ".") + "."
}

// Wrap breaks text into lines of at most 80 columns, each starting with prefix
// and ending in a newline, or returns nothing for an empty text.
func Wrap(prefix, text string) string {
	// An empty text has no lines.
	if text == "" {
		return ""
	}

	// Start a line for each word that would pass the limit.
	var b strings.Builder
	line := prefix
	for word := range strings.FieldsSeq(text) {
		if line != prefix && len(line)+1+len(word) > 80 {
			b.WriteString(line + "\n")
			line = prefix
		}
		if line != prefix {
			line += " "
		}
		line += word
	}
	return b.String() + line + "\n"
}
