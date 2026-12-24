package lang

import "strings"

// Reflow breaks text's paragraph again so that no line passes width, for a
// comment whose words a language changed.
func Reflow(width int, text string) string {
	var b strings.Builder
	line := ""
	for word := range strings.FieldsSeq(text) {
		if line != "" && len(line)+1+len(word) > width {
			b.WriteString(line + "\n")
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	return b.String() + line
}
