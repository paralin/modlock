package play

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/paralin/modlock/cmd/modlock/internal/account"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
	"github.com/paralin/modlock/peernet"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/session"
	"github.com/pkg/errors"
	"github.com/s4wave/spacewave/net/peer"
)

// TestJoinStepLines gives each step a joiner can reach its own line, so a
// step added to the daemon is not shown as the generic one.
func TestJoinStepLines(t *testing.T) {
	_, generic := joinStepLine(peernet.JoinStep_JOIN_STEP_UNSPECIFIED)
	seen := map[string]bool{generic: true}
	for value := range peernet.JoinStep_name {
		step := peernet.JoinStep(value)
		if step == peernet.JoinStep_JOIN_STEP_UNSPECIFIED {
			continue
		}
		if _, line := joinStepLine(step); seen[line] {
			t.Errorf("%v shows %q, which another step shows too", step, line)
		} else {
			seen[line] = true
		}
	}
}

// standInGame records how the game was launched. It has no install to mount
// content in.
type standInGame struct{ launched [][]string }

func (g *standInGame) LaunchDeadlock(_ context.Context, options ...string) error {
	g.launched = append(g.launched, options)
	return nil
}

func (g *standInGame) Deadlock() (string, error) { return "", errors.New("no install") }

// standInStream returns its events, then the end of the stream.
type standInStream struct {
	peernet.SRPCPeerNet_JoinClient
	events []*peernet.JoinEvent
}

func (s *standInStream) Recv() (*peernet.JoinEvent, error) {
	if len(s.events) == 0 {
		return nil, io.EOF
	}
	event := s.events[0]
	s.events = s.events[1:]
	return event, nil
}

// joinEvents are a join that gets a file in two parts, then its address.
func joinEvents() []*peernet.JoinEvent {
	return []*peernet.JoinEvent{
		{Body: &peernet.JoinEvent_Content{Content: &peernet.ContentPart{Path: "a.vpk", Data: []byte("one ")}}},
		{Body: &peernet.JoinEvent_Content{Content: &peernet.ContentPart{Path: "a.vpk", Data: []byte("two")}}},
		{Body: &peernet.JoinEvent_Address{Address: "10.0.0.2:27067"}},
	}
}

// TestGuestLaunchesASecureGame launches the game at the session's address
// without the option that keeps a player out of matchmaking, and gathers the
// mods' content whole.
func TestGuestLaunchesASecureGame(t *testing.T) {
	game := &standInGame{}
	g := &guest{out: &output.Printer{Brief: true}, steam: game, launch: true, mirror: session.NewMirror(), content: fstest.MapFS{}}
	if err := g.follow(t.Context(), &standInStream{events: joinEvents()}); err != nil {
		t.Fatal(err)
	}
	if len(game.launched) != 1 || !slices.Equal(game.launched[0], []string{"-console", "-condebug", "+connect", "10.0.0.2:27067"}) {
		t.Errorf("launched with %q", game.launched)
	}
	if got := string(g.content["a.vpk"].Data); got != "one two" {
		t.Errorf("gathered %q", got)
	}
}

// TestGuestWithoutALaunchNamesTheLine prints the console line that joins for a
// guest who joins by hand and for a PC without Steam, and returns why a join
// failed.
func TestGuestWithoutALaunchNamesTheLine(t *testing.T) {
	for _, g := range []*guest{
		{steam: &standInGame{}},
		{launch: true, noSteam: errors.New("no Steam")},
	} {
		g.out, g.mirror, g.content = &output.Printer{Brief: true}, session.NewMirror(), fstest.MapFS{}
		printed, _ := outputtest.Capture(t, func() (string, error) {
			return "", g.follow(t.Context(), &standInStream{events: joinEvents()})
		})
		if !strings.Contains(printed, "console, enter: connect 10.0.0.2:27067") {
			t.Errorf("printed %q", printed)
		}
		if game, ok := g.steam.(*standInGame); ok && len(game.launched) != 0 {
			t.Errorf("launched with %q", game.launched)
		}
	}
	g := &guest{out: &output.Printer{Brief: true}}
	failed := &peernet.JoinEvent{Body: &peernet.JoinEvent_Failed{Failed: &peernet.JoinFailure{Message: "the host left"}}}
	if err := g.follow(t.Context(), &standInStream{events: []*peernet.JoinEvent{failed}}); err == nil || err.Error() != "the host left" {
		t.Errorf("a failed join gave %v", err)
	}
}

// TestJoinRequest takes a join code as it is, and asks the service of a lobby
// link who hosts it, as the signed-in player.
func TestJoinRequest(t *testing.T) {
	// Name a host for one lobby.
	key, err := peernet.LoadKey(filepath.Join(t.TempDir(), "peer.pem"))
	if err != nil {
		t.Fatal(err)
	}
	id, err := peer.IDFromPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	host := &publish.DevLobbyHost{PeerId: id.String(), Secret: 77}
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer given" {
			t.Errorf("the service got %q", r.Header.Get("Authorization"))
		}
		data, _ := host.MarshalVT()
		_, _ = w.Write(data)
	}))
	defer service.Close()
	config := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, config)
	}
	path, err := account.SessionFile()
	if err != nil {
		t.Fatal(err)
	}
	session, err := (&publish.Session{Origin: service.URL, Token: "given", ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, session, 0o600); err != nil {
		t.Fatal(err)
	}

	// Read a code and a link.
	code := peernet.JoinCode{Host: id, Session: 77}.String()
	if got, err := joinRequest(t.Context(), code, service.URL); err != nil || got.GetCode() != code || got.GetLobby() {
		t.Errorf("the code asks for %v, %v", got, err)
	}
	if got, err := joinRequest(t.Context(), service.URL+"/lobby?lobby=1", service.URL); err != nil || got.GetCode() != code || !got.GetLobby() {
		t.Errorf("the link asks for %v, %v", got, err)
	}

	// Send the sign-in to no other service, and take only a real host.
	for _, link := range []string{"https://evil.example/lobby?lobby=1", service.URL + "/lobby"} {
		if got, err := joinRequest(t.Context(), link, service.URL); err == nil || !strings.Contains(err.Error(), "a lobby link is a lobby page on "+service.URL) {
			t.Errorf("%s asks for %v, %v", link, got, err)
		}
	}
	host.PeerId = "nobody"
	if got, err := joinRequest(t.Context(), service.URL+"/lobby?lobby=1", service.URL); err == nil || !strings.Contains(err.Error(), "read the lobby's host") {
		t.Errorf("a lobby without a real host asks for %v, %v", got, err)
	}
}
