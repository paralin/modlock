package kv3

import (
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/pkg/errors"
)

// DecodeText reads KeyValues3 text, the form Source 2's tools write for each
// other. Values decode as Decode's do; a flag before a value, as in
// resource_name:"materials/a.vmat", is dropped.
func DecodeText(text []byte) (any, error) {
	p := &textParser{rest: string(text)}
	value, err := p.value(0)
	if err != nil {
		line := 1 + strings.Count(string(text[:len(text)-len(p.rest)]), "\n")
		return nil, errors.Wrapf(err, "KeyValues3 text line %d", line)
	}
	return value, nil
}

// textParser reads KeyValues3 text from the front.
type textParser struct {
	// rest is the text still to read.
	rest string
}

// accept moves past token when the text goes on with it.
func (p *textParser) accept(token string) bool {
	rest, ok := strings.CutPrefix(p.rest, token)
	p.rest = rest
	return ok
}

// unexpected reports the next character as one no value or key starts with.
func (p *textParser) unexpected() error { return errors.Errorf("unexpected %q", p.rest[0]) }

// space skips white space, commas and comments, and reports whether any text
// is left.
func (p *textParser) space() bool {
	for {
		// Find how a comment here ends.
		p.rest = strings.TrimLeft(p.rest, " \t\r\n,")
		end := ""
		switch {
		case strings.HasPrefix(p.rest, "<!--"):
			end = "-->"
		case strings.HasPrefix(p.rest, "/*"):
			end = "*/"
		case strings.HasPrefix(p.rest, "//"):
			end = "\n"
		default:
			return p.rest != ""
		}

		// Move past it.
		_, p.rest, _ = strings.Cut(p.rest, end)
	}
}

// word reads a run of characters that ends at space or punctuation.
func (p *textParser) word() string {
	// Find the end of the run, then move past it.
	n := strings.IndexAny(p.rest, " \t\r\n,=:[]{}\"")
	if n < 0 {
		n = len(p.rest)
	}
	word := p.rest[:n]
	p.rest = p.rest[n:]
	return word
}

// quoted reads a string, on one line or between triple quotes.
func (p *textParser) quoted() (string, error) {
	// A triple quoted string is kept as it is written.
	if body, ok := strings.CutPrefix(p.rest, `"""`); ok {
		text, rest, ok := strings.Cut(body, `"""`)
		if !ok {
			return "", errors.New("a string has no end")
		}
		p.rest = rest
		return strings.TrimPrefix(strings.TrimPrefix(text, "\r"), "\n"), nil
	}

	// Any other may escape its characters.
	var out strings.Builder
	for i := 1; i < len(p.rest); i++ {
		c := p.rest[i]
		if c == '"' {
			p.rest = p.rest[i+1:]
			return out.String(), nil
		}
		if c == '\\' && i+1 < len(p.rest) {
			i++
			switch c = p.rest[i]; c {
			case 'n':
				c = '\n'
			case 't':
				c = '\t'
			}
		}
		out.WriteByte(c)
	}
	return "", errors.New("a string has no end")
}

// value reads one value, which sits depth levels down.
func (p *textParser) value(depth int) (any, error) {
	// Read a container, a string or binary data by its first character.
	if depth > maxDepth {
		return nil, errors.New("values nest too deeply")
	}
	if !p.space() {
		return nil, errors.New("a value is missing")
	}
	switch p.rest[0] {
	case '{':
		return p.object(depth)
	case '[':
		return p.array(depth)
	case '"':
		return p.quoted()
	case '#':
		return p.blob()
	}

	// Read a word: a constant, a flag with its value after it, or a number.
	word := p.word()
	switch word {
	case "":
		return nil, p.unexpected()
	case "null":
		return nil, nil
	case "true", "false":
		return word == "true", nil
	}
	if p.accept(":") {
		return p.value(depth + 1)
	}
	if n, err := strconv.ParseInt(word, 0, 64); err == nil {
		return n, nil
	}
	if n, err := strconv.ParseUint(word, 0, 64); err == nil {
		return n, nil
	}
	n, err := strconv.ParseFloat(word, 64)
	return n, errors.Wrapf(err, "read %q", word)
}

// object reads the keys and values up to a closing brace.
func (p *textParser) object(depth int) (any, error) {
	out := map[string]any{}
	err := p.items("}", "an object", func() (err error) {
		// Read the key, then its value past the equals sign.
		key := ""
		if p.rest[0] == '"' {
			if key, err = p.quoted(); err != nil {
				return err
			}
		} else if key = p.word(); key == "" {
			return p.unexpected()
		}
		if p.space(); !p.accept("=") {
			return errors.Errorf("%s has no value", key)
		}
		out[key], err = p.value(depth + 1)
		return err
	})
	return out, err
}

// array reads the values up to a closing bracket.
func (p *textParser) array(depth int) (any, error) {
	out := []any{}
	err := p.items("]", "an array", func() error {
		value, err := p.value(depth + 1)
		out = append(out, value)
		return err
	})
	return out, err
}

// items moves past a container's opening character, then calls item at each
// item up to the end character. name names the container in an error.
func (p *textParser) items(end, name string, item func() error) error {
	p.rest = p.rest[1:]
	for p.space() {
		if p.accept(end) {
			return nil
		}
		if err := item(); err != nil {
			return err
		}
	}
	return errors.Errorf("%s has no end", name)
}

// blob reads binary data written as hexadecimal bytes between #[ and ].
func (p *textParser) blob() (any, error) {
	// Find both brackets.
	body, opened := strings.CutPrefix(p.rest, "#[")
	digits, rest, closed := strings.Cut(body, "]")
	if !opened || !closed {
		return nil, errors.New("binary data has no end")
	}

	// Decode the digits between them.
	data, err := hex.DecodeString(strings.Join(strings.Fields(digits), ""))
	if err != nil {
		return nil, err
	}
	p.rest = rest
	return Blob{Size: len(data), Data: data}, nil
}
