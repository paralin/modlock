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
	p := &textParser{text: string(text)}
	value, err := p.value(0)
	if err != nil {
		line := 1 + strings.Count(p.text[:min(p.at, len(p.text))], "\n")
		return nil, errors.Wrapf(err, "KeyValues3 text line %d", line)
	}
	return value, nil
}

// textParser reads KeyValues3 text from at onward.
type textParser struct {
	text string
	at   int
}

// space skips white space, commas and comments.
func (p *textParser) space() {
	for p.at < len(p.text) {
		rest := p.text[p.at:]
		end, skip := "", 0
		switch {
		case strings.HasPrefix(rest, "<!--"):
			end, skip = "-->", 3
		case strings.HasPrefix(rest, "/*"):
			end, skip = "*/", 2
		case strings.HasPrefix(rest, "//"):
			end = "\n"
		case strings.IndexByte(" \t\r\n,", rest[0]) >= 0:
			p.at++
			continue
		default:
			return
		}

		// Move past the comment.
		n := strings.Index(rest, end)
		if n < 0 {
			p.at = len(p.text)
			return
		}
		p.at += n + skip
	}
}

// word reads a run of characters that ends at space or punctuation.
func (p *textParser) word() string {
	// Find where the word ends.
	n := strings.IndexAny(p.text[p.at:], " \t\r\n,=:[]{}\"")
	if n < 0 {
		n = len(p.text) - p.at
	}

	// Take it.
	word := p.text[p.at : p.at+n]
	p.at += n
	return word
}

// quoted reads a string, on one line or between triple quotes.
func (p *textParser) quoted() (string, error) {
	// A triple quoted string is kept as it is written.
	rest := p.text[p.at:]
	if body, ok := strings.CutPrefix(rest, `"""`); ok {
		n := strings.Index(body, `"""`)
		if n < 0 {
			return "", errors.New("a string has no end")
		}
		p.at += n + 6
		return strings.TrimPrefix(strings.TrimPrefix(body[:n], "\r"), "\n"), nil
	}

	// Any other may escape its characters.
	var out strings.Builder
	for i := 1; i < len(rest); i++ {
		switch rest[i] {
		case '"':
			p.at += i + 1
			return out.String(), nil
		case '\\':
			i++
			if i == len(rest) {
				break
			}
			switch rest[i] {
			case 'n':
				out.WriteByte('\n')
			case 't':
				out.WriteByte('\t')
			default:
				out.WriteByte(rest[i])
			}
		default:
			out.WriteByte(rest[i])
		}
	}
	return "", errors.New("a string has no end")
}

// value reads one value, which sits depth levels down.
func (p *textParser) value(depth int) (any, error) {
	// Find where the value starts.
	if depth > maxDepth {
		return nil, errors.New("values nest too deeply")
	}
	p.space()
	if p.at == len(p.text) {
		return nil, errors.New("a value is missing")
	}

	// Punctuation opens a container, a string or binary data.
	switch p.text[p.at] {
	case '{':
		p.at++
		return p.object(depth)
	case '[':
		p.at++
		return p.array(depth)
	case '"':
		return p.quoted()
	case '#':
		return p.blob()
	}

	// A word may be a constant, or a flag with its value after it.
	word := p.word()
	switch word {
	case "":
		return nil, errors.Errorf("unexpected %q", p.text[p.at])
	case "null":
		return nil, nil
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	if p.at < len(p.text) && p.text[p.at] == ':' {
		p.at++
		return p.value(depth + 1)
	}

	// Any other word is a number.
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
	for {
		p.space()
		if p.at == len(p.text) {
			return nil, errors.New("an object has no end")
		}
		if p.text[p.at] == '}' {
			p.at++
			return out, nil
		}

		// Read the key.
		key := ""
		if p.text[p.at] == '"' {
			var err error
			if key, err = p.quoted(); err != nil {
				return nil, err
			}
		} else if key = p.word(); key == "" {
			return nil, errors.Errorf("unexpected %q", p.text[p.at])
		}

		// Read its value past the equals sign.
		p.space()
		if p.at == len(p.text) || p.text[p.at] != '=' {
			return nil, errors.Errorf("%s has no value", key)
		}
		p.at++
		value, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		out[key] = value
	}
}

// array reads the values up to a closing bracket.
func (p *textParser) array(depth int) (any, error) {
	out := []any{}
	for {
		p.space()
		if p.at == len(p.text) {
			return nil, errors.New("an array has no end")
		}
		if p.text[p.at] == ']' {
			p.at++
			return out, nil
		}
		value, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		out = append(out, value)
	}
}

// blob reads binary data written as hexadecimal bytes between #[ and ].
func (p *textParser) blob() (any, error) {
	// Find the bytes between the brackets.
	rest, ok := strings.CutPrefix(p.text[p.at:], "#[")
	end := strings.IndexByte(rest, ']')
	if !ok || end < 0 {
		return nil, errors.New("binary data has no end")
	}

	// Decode them and move past the closing bracket.
	data, err := hex.DecodeString(strings.Join(strings.Fields(rest[:end]), ""))
	if err != nil {
		return nil, err
	}
	p.at += end + 3
	return Blob{Size: len(data), Data: data}, nil
}
