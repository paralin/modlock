package scriptc

import (
	"bytes"
	"strings"

	"github.com/pkg/errors"
)

// jsonAttribute is the import attribute a JSON module takes in an ES module.
// TypeScript's bundler resolution imports a JSON module without it, but
// scriptc compiles the program as Node runs it, and Node refuses such an
// import with a TypeError when the program starts.
const jsonAttribute = " with { type: 'json' }"

// Lower prepares one TypeScript source file for scriptc, keeping every line
// at its number. It gives each static import or re-export of a JSON module
// that names no attributes the JSON type attribute, so the module loads as
// it does under the mod's bundler resolution. In a TSX file (tsx) it also
// rewrites the JSX as calls to the modlock library's jsx, since scriptc
// compiles TypeScript but not JSX. An element becomes jsx(type, props, key).
// A component renders in place inside a fragment, and a fragment element
// holds its children, as the library's jsx builds them at run time, so both
// runtimes build the same tree.
func Lower(source []byte, tsx bool) ([]byte, error) {
	// Lower the file's code, naming the line where it fails.
	l := &lowerer{src: source, jsx: tsx}
	var out strings.Builder
	if _, err := l.code(&out, false); err != nil {
		return nil, errors.Wrapf(err, "line %d", l.line())
	}

	// Import jsx only into a file that calls it.
	switch {
	case l.lowered:
		return []byte(jsxImport + out.String()), nil
	case l.attributed:
		return []byte(out.String()), nil
	default:
		return source, nil
	}
}

// lowerer scans TypeScript source, copying it through, giving each JSON
// import its attribute and, in TSX, rewriting each JSX element it meets.
type lowerer struct {
	// src is the source being lowered.
	src []byte
	// pos is the offset of the next byte to read.
	pos int
	// jsx reports whether the source is TSX, whose elements are rewritten.
	jsx bool
	// lowered reports whether any element was rewritten.
	lowered bool
	// attributed reports whether any JSON import gained its attribute.
	attributed bool
}

// line returns the line number of pos, for errors.
func (l *lowerer) line() int {
	return bytes.Count(l.src[:min(l.pos, len(l.src))], []byte("\n")) + 1
}

// code copies code to out until the end of the source or, when nested, the
// unmatched closing brace of an expression container or template
// substitution, which it leaves unread. It reports whether the code held any
// token besides whitespace and comments.
//
// Whether a slash or an angle bracket starts a regular expression or an
// element depends on the token before it: after an operand it is an operator.
//
// At the top level, it notes the word before each string literal, so a
// module specifier after import or from is known, and whether the
// declaration it is in imports or exports types only.
func (l *lowerer) code(out *strings.Builder, nested bool) (bool, error) {
	// Walk the tokens, keeping what the next one's meaning depends on.
	depth, operand, tokens := 0, false, false
	previous, typesOnly := "", false
	for l.pos < len(l.src) {
		c := l.src[l.pos]

		// Copy whitespace and comments, which change no state.
		if isSpace(c) {
			out.WriteByte(c)
			l.pos++
			continue
		}
		if l.has("//") || l.has("/*") {
			if err := l.comment(out); err != nil {
				return tokens, err
			}
			continue
		}

		// End a nested expression at its unmatched closing brace.
		if c == '}' && depth == 0 && nested {
			return tokens, nil
		}

		// Copy one token, noting whether it ends an operand and, at the
		// top level, the word it is.
		tokens = true
		word := ""
		switch {
		case c == '"' || c == '\'':
			start := l.pos
			if err := l.quoted(out); err != nil {
				return tokens, err
			}
			if !nested && depth == 0 && (previous == "import" || previous == "from") && !typesOnly && l.unattributedJSON(start) {
				out.WriteString(jsonAttribute)
				l.attributed = true
			}
			operand = true
		case c == '`':
			if err := l.template(out); err != nil {
				return tokens, err
			}
			operand = true
		case c == '/' && !operand:
			if err := l.regexp(out); err != nil {
				return tokens, err
			}
			operand = true
		case c == '<' && l.jsx && !operand && l.startsElement():
			call, err := l.element()
			if err != nil {
				return tokens, err
			}
			out.WriteString(call)
			operand = true
		case c == '{' || c == '(' || c == '[':
			depth++
			out.WriteByte(c)
			l.pos++
			operand = false
		case c == '}' || c == ')' || c == ']':
			depth--
			out.WriteByte(c)
			l.pos++
			operand = c != '}'
		case isWordByte(c):
			word = l.word()
			out.WriteString(word)
			operand = !expressionKeywords[word]
			switch {
			case word == "import" || word == "export":
				typesOnly = false
			case word == "type" && (previous == "import" || previous == "export"):
				typesOnly = true
			}
		case c == '!' && operand:
			// A non-null assertion leaves its operand an operand.
			out.WriteByte(c)
			l.pos++
		default:
			out.WriteByte(c)
			l.pos++
			operand = false
		}
		previous = word
	}
	if nested {
		return tokens, errors.New("unclosed expression")
	}
	return tokens, nil
}

// expressionKeywords are the keywords an expression may follow, so a slash or
// an angle bracket after one starts an operand.
var expressionKeywords = map[string]bool{
	"await": true, "case": true, "default": true, "delete": true, "do": true,
	"else": true, "in": true, "instanceof": true, "new": true, "of": true,
	"return": true, "throw": true, "typeof": true, "void": true, "yield": true,
}

// unattributedJSON reports whether the string literal from start to pos names
// a JSON module and no import attributes follow it.
func (l *lowerer) unattributedJSON(start int) bool {
	if !strings.HasSuffix(string(l.src[start+1:l.pos-1]), ".json") {
		return false
	}
	// Strict code has no with statement, so a with after the specifier,
	// even on the next line, starts its attributes.
	rest := bytes.TrimLeft(l.src[l.pos:], " \t\r\n")
	for _, keyword := range []string{"with", "assert"} {
		if after, ok := bytes.CutPrefix(rest, []byte(keyword)); ok && (len(after) == 0 || !isWordByte(after[0])) {
			return false
		}
	}
	return true
}

// has reports whether the source at pos starts with prefix.
func (l *lowerer) has(prefix string) bool {
	return bytes.HasPrefix(l.src[l.pos:], []byte(prefix))
}

// comment copies one line or block comment.
func (l *lowerer) comment(out *strings.Builder) error {
	// Find where the comment ends: a line comment at its newline, which
	// stays outside it, or at the end of the source.
	end, closing := "\n", 0
	if l.has("/*") {
		end, closing = "*/", 2
	}
	n := bytes.Index(l.src[l.pos+2:], []byte(end))
	if n < 0 {
		if closing != 0 {
			return errors.New("unclosed comment")
		}
		n = len(l.src) - l.pos - 2
	}

	// Copy it.
	stop := l.pos + 2 + n + closing
	out.Write(l.src[l.pos:stop])
	l.pos = stop
	return nil
}

// quoted copies one string literal.
func (l *lowerer) quoted(out *strings.Builder) error {
	start, quote := l.pos, l.src[l.pos]
	for l.pos++; l.pos < len(l.src); l.pos++ {
		switch l.src[l.pos] {
		case '\\':
			l.pos++
		case quote:
			l.pos++
			out.Write(l.src[start:l.pos])
			return nil
		case '\n':
			return errors.New("unclosed string")
		}
	}
	return errors.New("unclosed string")
}

// template copies one template literal, lowering the code it substitutes.
func (l *lowerer) template(out *strings.Builder) error {
	out.WriteByte('`')
	for l.pos++; l.pos < len(l.src); {
		switch {
		case l.src[l.pos] == '\\' && l.pos+1 < len(l.src):
			out.Write(l.src[l.pos : l.pos+2])
			l.pos += 2
		case l.src[l.pos] == '`':
			out.WriteByte('`')
			l.pos++
			return nil
		case l.has("${"):
			out.WriteString("${")
			l.pos += 2
			if _, err := l.code(out, true); err != nil {
				return err
			}
			out.WriteByte('}')
			l.pos++
		default:
			out.WriteByte(l.src[l.pos])
			l.pos++
		}
	}
	return errors.New("unclosed template")
}

// regexp copies one regular expression literal and its flags.
func (l *lowerer) regexp(out *strings.Builder) error {
	start, class := l.pos, false
	for l.pos++; l.pos < len(l.src); l.pos++ {
		switch c := l.src[l.pos]; {
		case c == '\\':
			l.pos++
		case c == '[':
			class = true
		case c == ']':
			class = false
		case c == '/' && !class:
			l.pos++
			for l.pos < len(l.src) && isWordByte(l.src[l.pos]) {
				l.pos++
			}
			out.Write(l.src[start:l.pos])
			return nil
		case c == '\n':
			return errors.New("unclosed regular expression")
		}
	}
	return errors.New("unclosed regular expression")
}

// word reads one identifier, keyword or number.
func (l *lowerer) word() string {
	start := l.pos
	for l.pos < len(l.src) && isWordByte(l.src[l.pos]) {
		l.pos++
	}
	return string(l.src[start:l.pos])
}

// isSpace reports whether c is whitespace.
func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}

// isWordByte reports whether c may appear in an identifier or a number; bytes
// of non-ASCII characters count, so such identifiers read whole.
func isWordByte(c byte) bool {
	return c == '_' || c == '$' || c >= 0x80 ||
		c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
