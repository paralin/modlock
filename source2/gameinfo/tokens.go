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
	s := scanner{source: source}
	for {
		// Find where the next token starts.
		if err := s.space(); err != nil {
			return nil, err
		}
		if s.at == len(source) {
			return out, nil
		}

		// Read it. Braces are structure only outside quotes.
		start := s.at
		var value string
		switch source[start] {
		case '{', '}':
			s.at++
			value = source[start:s.at]
		case '"':
			var err error
			if value, err = s.quoted(); err != nil {
				return nil, err
			}
		default:
			value = s.bare()
		}
		out = append(out, token{value, start, s.at})
	}
}

// scanner reads KeyValues text from at onward.
type scanner struct {
	// source is the text.
	source string
	// at is the offset of the next byte.
	at int
}

// next reports whether the text goes on with prefix.
func (s *scanner) next(prefix string) bool {
	return strings.HasPrefix(s.source[s.at:], prefix)
}

// space skips whitespace and comments.
func (s *scanner) space() error {
	for s.at < len(s.source) {
		switch {
		case s.source[s.at] <= ' ':
			s.at++
		case s.next("//"):
			end := strings.IndexByte(s.source[s.at:], '\n')
			if end < 0 {
				s.at = len(s.source)
				return nil
			}
			s.at += end + 1
		case s.next("/*"):
			end := strings.Index(s.source[s.at+2:], "*/")
			if end < 0 {
				return errors.New("gameinfo.gi has an unfinished comment")
			}
			s.at += end + 4
		default:
			return nil
		}
	}
	return nil
}

// quoted reads a quoted value and returns it unescaped.
func (s *scanner) quoted() (string, error) {
	// Read up to the closing quote.
	s.at++
	var value strings.Builder
	for s.at < len(s.source) && s.source[s.at] != '"' {
		if s.next(`\\`) || s.next(`\"`) {
			s.at++
		}
		value.WriteByte(s.source[s.at])
		s.at++
	}
	if s.at == len(s.source) {
		return "", errors.New("gameinfo.gi has an unfinished quoted value")
	}

	// Skip the quote.
	s.at++
	return value.String(), nil
}

// bare reads an unquoted value, which may hold slashes, wildcards and |path|
// names.
func (s *scanner) bare() string {
	start := s.at
	for s.at < len(s.source) && s.source[s.at] > ' ' && strings.IndexByte(`{}"`, s.source[s.at]) < 0 {
		if s.next("//") || s.next("/*") {
			break
		}
		s.at++
	}
	return s.source[start:s.at]
}
