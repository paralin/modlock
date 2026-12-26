package play

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/s4wave/spacewave/net/peer"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/peernet"
	"github.com/paralin/modlock/publish"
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
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer given" {
			t.Errorf("the service got %q", r.Header.Get("Authorization"))
		}
		data, _ := host.MarshalVT()
		_, _ = w.Write(data)
	}))
	defer server.Close()
	sessionPath := filepath.Join(t.TempDir(), "session.json")
	saved, err := (&publish.Session{Origin: server.URL, Token: "given", ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	write(t, sessionPath, string(saved))
	service := &publish.Hyperline{Origin: server.URL, SessionFile: sessionPath}

	// Read a code and a link.
	code := peernet.JoinCode{Host: id, Session: 77}.String()
	if got, err := joinRequest(t.Context(), code, service); err != nil || got.GetCode() != code || got.GetLobby() {
		t.Errorf("the code asks for %v, %v", got, err)
	}
	if got, err := joinRequest(t.Context(), server.URL+"/lobby?lobby=1", service); err != nil || got.GetCode() != code || !got.GetLobby() {
		t.Errorf("the link asks for %v, %v", got, err)
	}

	// Send the sign-in to no other service, and take only a real host.
	for _, link := range []string{"https://evil.example/lobby?lobby=1", server.URL + "/lobby"} {
		if got, err := joinRequest(t.Context(), link, service); err == nil || !strings.Contains(err.Error(), "a lobby link is a lobby page on "+server.URL) {
			t.Errorf("%s asks for %v, %v", link, got, err)
		}
	}
	host.PeerId = "nobody"
	if got, err := joinRequest(t.Context(), server.URL+"/lobby?lobby=1", service); err == nil || !strings.Contains(err.Error(), "read the lobby's host") {
		t.Errorf("a lobby without a real host asks for %v, %v", got, err)
	}
}
