package play

import (
	"context"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/peernet"
	"github.com/paralin/modlock/session"
	"github.com/pkg/errors"
)

type standInSteam struct{ launched [][]string }

func (s *standInSteam) LaunchDeadlock(_ context.Context, options ...string) error {
	s.launched = append(s.launched, options)
	return nil
}

func (s *standInSteam) Deadlock() (string, error) { return "", errors.New("no install") }

// TestGuestLaunchesASecureGame launches the game at the session's address
// without -insecure, and gathers the mods' content whole.
func TestGuestLaunchesASecureGame(t *testing.T) {
	steam := &standInSteam{}
	g := &guest{
		send:    func(report.Report) {},
		steam:   steam,
		mirror:  session.NewMirror(),
		content: fstest.MapFS{},
	}
	for _, ev := range []*peernet.JoinEvent{
		{Body: &peernet.JoinEvent_Content{Content: &peernet.ContentPart{Path: "a.vpk", Data: []byte("one ")}}},
		{Body: &peernet.JoinEvent_Content{Content: &peernet.ContentPart{Path: "a.vpk", Data: []byte("two")}}},
		{Body: &peernet.JoinEvent_Address{Address: "10.0.0.2:27067"}},
	} {
		if err := g.follow(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}
	if len(steam.launched) != 1 || !slices.Equal(steam.launched[0], []string{"-console", "-condebug", "+connect", "10.0.0.2:27067"}) {
		t.Errorf("launched with %q", steam.launched)
	}
	if got := string(g.content["a.vpk"].Data); got != "one two" {
		t.Errorf("gathered %q", got)
	}
}

// TestGuestWithoutALaunchNamesTheLine prints the console connect line when
// NoGame is set without launching Steam.
func TestGuestWithoutALaunchNamesTheLine(t *testing.T) {
	steam := &standInSteam{}
	var lines []string
	g := &guest{
		JoinOptions: JoinOptions{NoGame: true},
		send:        func(r report.Report) { lines = append(lines, r.Line().Text) },
		steam:       steam,
		mirror:      session.NewMirror(),
		content:     fstest.MapFS{},
	}
	if err := g.follow(t.Context(), &peernet.JoinEvent{Body: &peernet.JoinEvent_Address{Address: "10.0.0.2:27067"}}); err != nil {
		t.Fatal(err)
	}
	if len(steam.launched) != 0 {
		t.Errorf("NoGame launched %q", steam.launched)
	}
	if !slices.ContainsFunc(lines, func(s string) bool { return strings.Contains(s, "connect 10.0.0.2:27067") }) {
		t.Errorf("lines %q lack connect 10.0.0.2:27067", lines)
	}
}
