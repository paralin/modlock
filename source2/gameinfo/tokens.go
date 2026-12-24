package gameinfo

import (
	"strings"

	"github.com/pkg/errors"
)

// token is one KeyValues token with its offsets in the source, so an edit
// keeps every other byte of the file as it was.
type token struct {
	// value is the unquoted token.
	value string
	// start is the offset of the token's first byte.
	start int
	// end is the offset just past the token's last byte.
	end int
}

// tokens splits Valve's KeyValues text into tokens, skipping whitespace and
// comments. Quoted values unescape only \\ and \", as the engine does.
func tokens(source string) ([]token, error) {
	var out []token
	for at := 0; at < len(source); {
		start, rest := at, source[at:]
		switch {
		case rest[0] <= ' ':
			at++
		case strings.HasPrefix(rest, "//"):
			line, _, _ := strings.Cut(rest, "\n")
			at += len(line)
		case strings.HasPrefix(rest, "/*"):
			comment, _, ok := strings.Cut(rest[2:], "*/")
			if !ok {
				return nil, errors.New("gameinfo.gi has an unfinished comment")
			}
			at += len(comment) + 4
		case rest[0] == '{' || rest[0] == '}':
			// Braces are structure only outside quotes.
			at++
			out = append(out, token{rest[:1], start, at})
		case rest[0] == '"':
			value, length, ok := unquote(rest)
			if !ok {
				return nil, errors.New("gameinfo.gi has an unfinished quoted value")
			}
			at += length
			out = append(out, token{value, start, at})
		default:
			at += unquotedLength(rest)
			out = append(out, token{source[start:at], start, at})
		}
	}
	return out, nil
}

// unquote returns the value of the quoted text source opens with, its length
// with both quotes, and whether it is closed.
func unquote(source string) (string, int, bool) {
	var value strings.Builder
	for at := 1; at < len(source); at++ {
		if source[at] == '"' {
			return value.String(), at + 1, true
		}
		if source[at] == '\\' && at+1 < len(source) && (source[at+1] == '\\' || source[at+1] == '"') {
			at++
		}
		value.WriteByte(source[at])
	}
	return "", 0, false
}

// unquotedLength returns the length of the unquoted value source opens with,
// which may hold slashes, wildcards and |path| names but no comment.
func unquotedLength(source string) int {
	for at := range len(source) {
		rest := source[at:]
		if rest[0] <= ' ' || strings.IndexByte("{}\"", rest[0]) >= 0 || strings.HasPrefix(rest, "//") || strings.HasPrefix(rest, "/*") {
			return at
		}
	}
	return len(source)
}
