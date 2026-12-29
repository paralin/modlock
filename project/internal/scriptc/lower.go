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
	// note is called with each token as it is copied, when set: a word, a byte
	// of punctuation, a string literal in its quotes, or the first byte of any
	// other literal or element, whose own code follows.
	note func(token string)
}

// line returns the line number of pos, for errors.
func (l *lowerer) line() int {
	return bytes.Count(l.src[:min(l.pos, len(l.src))], []byte("\n")) + 1
}

// scan is what code remembers of the tokens it has copied, on which the
// meaning of the next one depends.
type scan struct {
	// nested reports whether the code is inside an expression container or a
	// template substitution.
	nested bool
	// depth is how many brackets are open.
	depth int
	// operand reports whether the last token ended an operand.
	operand bool
	// previous is the last token when it was a word, or empty.
	previous string
	// typesOnly reports whether the last import or export declaration names
	// types only.
	typesOnly bool
}

// module reports whether a string literal here is a module specifier: at the
// top level, after import or from, in a declaration of more than types.
func (s *scan) module() bool {
	return !s.nested && s.depth == 0 && !s.typesOnly && (s.previous == "import" || s.previous == "from")
}

// expression reports whether a slash or an angle bracket here starts a
// regular expression or an element: after an operand it is an operator.
func (s *scan) expression() bool { return !s.operand }

// word notes a word.
func (s *scan) word(word string) {
	switch {
	case word == "import" || word == "export":
		s.typesOnly = false
	case word == "type" && (s.previous == "import" || s.previous == "export"):
		s.typesOnly = true
	}
	s.operand, s.previous = !expressionKeywords[word], word
}

// value notes a literal or an element, each of which is an operand.
func (s *scan) value() {
	s.operand, s.previous = true, ""
}

// symbol notes one byte of punctuation.
func (s *scan) symbol(c byte) {
	s.previous = ""
	switch c {
	case '{', '(', '[':
		s.depth++
		s.operand = false
	case '}', ')', ']':
		s.depth--
		s.operand = c != '}'
	case '!':
		// A non-null assertion leaves its operand an operand.
	default:
		s.operand = false
	}
}

// code copies code to out until the end of the source or, when nested, the
// unmatched closing brace of an expression container or template
// substitution, which it leaves unread. It reports whether the code held any
// token besides whitespace and comments.
func (l *lowerer) code(out *strings.Builder, nested bool) (bool, error) {
	s, tokens := &scan{nested: nested}, false
	for l.pos < len(l.src) {
		// Copy whitespace and comments, which change no state.
		c := l.src[l.pos]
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
		if c == '}' && s.depth == 0 && nested {
			return tokens, nil
		}

		// Copy one token.
		tokens = true
		if err := l.token(out, s); err != nil {
			return tokens, err
		}
	}
	if nested {
		return tokens, errors.New("unclosed expression")
	}
	return tokens, nil
}

// token copies one token to out and notes it in s.
func (l *lowerer) token(out *strings.Builder, s *scan) error {
	// Copy a word or a byte of punctuation.
	c := l.src[l.pos]
	quote := c == '"' || c == '\'' || c == '`'
	expression := s.expression() && (c == '/' || c == '<' && l.jsx && l.startsElement())
	if !quote && !expression {
		if isWordByte(c) {
			word := l.word()
			out.WriteString(word)
			s.word(word)
			l.noted(word)
			return nil
		}
		out.WriteByte(c)
		l.pos++
		s.symbol(c)
		l.noted(string(rune(c)))
		return nil
	}

	// Copy a literal or lower an element, each of which is an operand.
	module := s.module()
	s.value()
	if c == '`' || c == '/' || c == '<' {
		l.noted(string(rune(c)))
	}
	switch c {
	case '`':
		return l.template(out)
	case '/':
		return l.regexp(out)
	case '<':
		call, err := l.element()
		out.WriteString(call)
		return err
	default:
		return l.text(out, module)
	}
}

// noted reports a token to note, if anything listens.
func (l *lowerer) noted(token string) {
	if l.note != nil {
		l.note(token)
	}
}

// text copies one string literal. When it is a module specifier that names a
// JSON module and no attributes follow, text adds the JSON type attribute.
func (l *lowerer) text(out *strings.Builder, module bool) error {
	start := l.pos
	if err := l.quoted(out); err != nil {
		return err
	}
	l.noted(string(l.src[start:l.pos]))
	if module && l.unattributedJSON(start) {
		out.WriteString(jsonAttribute)
		l.attributed = true
	}
	return nil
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
