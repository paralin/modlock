package peernet

import (
	"strings"
	"testing"

	"github.com/s4wave/spacewave/net/crypto"
	"github.com/s4wave/spacewave/net/peer"
)

// newPeer returns the ID of a new peer.
func newPeer(t *testing.T) peer.ID {
	t.Helper()
	key, _, err := crypto.GenerateEd25519Key(nil)
	if err != nil {
		t.Fatal(err)
	}
	id, err := peer.IDFromPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// TestJoinCode reads back the code it formats, with the spaces a person pastes
// around it, and gives each session a secret of its own.
func TestJoinCode(t *testing.T) {
	host := newPeer(t)
	first, second := newJoinCode(host), newJoinCode(host)
	if first.Host != host || first.Session == 0 || first.Session == second.Session {
		t.Errorf("made %v and %v", first, second)
	}
	for _, code := range []JoinCode{first, {Host: host, Session: 1}, {Host: host, Session: 1<<64 - 1}} {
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
