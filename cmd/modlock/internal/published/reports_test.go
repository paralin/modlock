package published

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/paralin/modlock/cmd/modlock/internal/account"
	"github.com/paralin/modlock/publish"
)

// useReports signs the test in to a service that answers each path with its
// message, and returns the service's address and the queries it got.
func useReports(t *testing.T, answers map[string]interface{ MarshalVT() ([]byte, error) }) (origin string, queries *[]string) {
	// Serve the answers to this sign-in only.
	t.Helper()
	queries = &[]string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer := answers[r.URL.Path]
		if answer == nil || r.Header.Get("Authorization") != "Bearer given" {
			t.Errorf("the service got %s with %q", r.URL, r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusNotFound)
			return
		}
		*queries = append(*queries, r.URL.Query().Encode())
		reply(t, w, answer)
	}))
	t.Cleanup(server.Close)

	// Save the sign-in, away from any project.
	useDemo(t)
	t.Chdir(t.TempDir())
	path, err := account.SessionFile()
	if err != nil {
		t.Fatal(err)
	}
	session := &publish.Session{Origin: server.URL, Token: "given", ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}
	data, err := session.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return server.URL, queries
}

// TestProblems prints a mod's problems with what a person needs to fix them.
func TestProblems(t *testing.T) {
	// Report one slow problem and one failure.
	origin, queries := useReports(t, map[string]interface{ MarshalVT() ([]byte, error) }{
		"/api/mods/diagnostics": &publish.DiagnosticsResponse{Problems: []*publish.Problem{
			{Message: "tick took too long", Version: "1.0.0", Count: 3, Slow: true, WorstMs: 40, LastSamples: &publish.StackSamples{
				Total: 5, Stacks: []*publish.HotStack{{Samples: 4, Frames: []*publish.StackFrame{
					{Function: "onTick", File: "main.ts", Line: 12}, {Function: "loop"},
				}}},
			}},
			{Id: "p2", Message: "boom", Version: "1.0.1", Count: 1, LastError: "boom at main.ts:3", LastLog: []string{"before"}},
		}},
	})

	// Read them as a person and as a program.
	const want = "problem: tick took too long\nkind: slow  release: 1.0.0  count: 3  worst: 40 ms\n" +
		"hot stacks (5 samples):\n  4x  onTick (main.ts:12) <- loop\n\n" +
		"problem: boom\nid: p2\nkind: failure  release: 1.0.1  count: 1\nlast error: boom at main.ts:3\n" +
		"mod log before last occurrence:\n  before\n"
	if text := printed(t, "problems", "--origin", origin, "demo"); text != want {
		t.Errorf("problems printed:\n%s\nwant:\n%s", text, want)
	}
	if text := printed(t, "--json", "problems", "--origin", origin, "demo"); !strings.Contains(text, `"message": "boom"`) {
		t.Errorf("problems printed %q for a program", text)
	}
	if got := strings.Join(*queries, " "); got != "slug=demo slug=demo" {
		t.Errorf("the service was asked for %q", got)
	}
	refused(t, "pass a mod slug or run inside a mod directory", "problems", "--origin", origin)
}

// TestReportsSayWhenThereIsNothing prints one line for each empty report.
func TestReportsSayWhenThereIsNothing(t *testing.T) {
	origin, _ := useReports(t, map[string]interface{ MarshalVT() ([]byte, error) }{
		"/api/mods/diagnostics": &publish.DiagnosticsResponse{},
		"/api/mods/lobbies":     &publish.LobbiesResponse{},
		"/api/mods/perf":        &publish.PerfResponse{},
		"/api/mods/logs":        &publish.LogsResponse{},
	})
	for command, want := range map[string]string{
		"problems": "No problems reported.\n", "lobbies": "No active lobbies.\n",
		"perf": "No performance minutes recorded.\n", "logs": "",
	} {
		if text := printed(t, command, "--origin", origin, "demo"); text != want {
			t.Errorf("%s printed %q, want %q", command, text, want)
		}
	}
}

// TestLobbies prints a row for each lobby.
func TestLobbies(t *testing.T) {
	origin, _ := useReports(t, map[string]interface{ MarshalVT() ([]byte, error) }{
		"/api/mods/lobbies": &publish.LobbiesResponse{Lobbies: []*publish.LiveLobby{
			{LobbyId: "lobby-1", Version: "1.0.0", PlayerCount: 8, FrameP99Ms: 7.5, SkipRatePct: 1.25, Region: "ewr", HostClass: "fast"},
		}},
	})
	lines := strings.Split(printed(t, "lobbies", "--origin", origin, "demo"), "\n")
	if len(lines) != 3 || strings.Join(strings.Fields(lines[1]), " ") != "lobby-1 1.0.0 8 7.50 1.2 ewr (fast)" {
		t.Errorf("lobbies printed %q", lines)
	}
	if text := printed(t, "--json", "lobbies", "--origin", origin, "demo"); !strings.Contains(text, `"lobby-1"`) {
		t.Errorf("lobbies printed %q for a program", text)
	}
}
