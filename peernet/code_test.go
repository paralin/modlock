package peernet

import (
	"strings"
	"testing"
)

// TestJoinCode reads back the code it formats, with the spaces a person pastes
// around it.
func TestJoinCode(t *testing.T) {
	host := newPeer(t)
	for _, code := range []JoinCode{{Host: host, Session: 1}, {Host: host, Session: 42}, {Host: host, Session: 1<<64 - 1}} {
		if got, err := ParseJoinCode(" " + code.String() + "\n"); err != nil || got != code {
			t.Errorf("read %v, %v; want %v", got, err, code)
		}
	}
}

// TestParseJoinCodeRefuses says which part of a code is wrong.
func TestParseJoinCodeRefuses(t *testing.T) {
	host := newPeer(t).String()
	for code, want := range map[string]string{
		"":                          "a dash and the session",
		host:                        "a dash and the session",
		"-1":                        "read the join code's peer",
		"0OIl-1":                    "read the join code's peer",
		host + "-":                  "session is not valid",
		host + "-0":                 "session is not valid",
		host + "-xyz":               "session is not valid",
		host + "-1-2":               "session is not valid",
		host + "-10000000000000000": "session is not valid",
	} {
		if got, err := ParseJoinCode(code); got != (JoinCode{}) || err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: read %v, %v; want %q", code, got, err, want)
		}
	}
}
