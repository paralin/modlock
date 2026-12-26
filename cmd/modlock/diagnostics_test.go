package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/paralin/modlock/publish"
)

// heldLogs is a service that holds the same log lines at every request.
type heldLogs struct {
	reports
	entries []*publish.LogEntry
}

// Logs returns the lines.
func (h heldLogs) Logs(context.Context, string, string, string) (*publish.LogsResponse, error) {
	return &publish.LogsResponse{Entries: h.entries}, nil
}

// TestFollowLogsPrintsADocumentPerLine follows a mod's log as a program: each
// line is a JSON document of its own, two lines of one moment both print, and
// ending the command is not an error.
func TestFollowLogsPrintsADocumentPerLine(t *testing.T) {
	// Follow until the lines are read.
	ctx, cancel := context.WithCancel(t.Context())
	reader, writer := io.Pipe()
	out := &printer{stdout: writer, json: true}
	held := heldLogs{entries: []*publish.LogEntry{{AtUnixMillis: 5, Line: "one"}, {AtUnixMillis: 5, Line: "two"}}}
	ended := make(chan error, 1)
	go func() {
		ended <- followLogs(ctx, out, held, "demo", "", "")
		_ = writer.Close()
	}()

	// Read each document.
	decoder := json.NewDecoder(reader)
	for _, want := range []string{"one", "two"} {
		var entry struct{ Line string }
		if err := decoder.Decode(&entry); err != nil || entry.Line != want {
			t.Fatalf("read %q, %v, want %q", entry.Line, err, want)
		}
	}

	// End it, with nothing more printed.
	cancel()
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		t.Errorf("after the lines: %v, want the end", err)
	}
	if err := <-ended; err != nil {
		t.Error(err)
	}
}

// useReports serves canned protobuf responses for report commands and saves a
// matching sign-in in a fresh config directory, away from any project.
func useReports(t *testing.T, answers map[string]interface{ MarshalVT() ([]byte, error) }) (string, *[]string) {
	// Serve each route and record its query string.
	t.Helper()
	queries := new([]string)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer, ok := answers[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		*queries = append(*queries, r.URL.Query().Encode())
		data, err := answer.MarshalVT()
		if err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		_, _ = w.Write(data)
	}))
	t.Cleanup(server.Close)

	// Save the sign-in, away from any project.
	keepConfig(t)
	t.Chdir(t.TempDir())
	path, err := hyperlineSessionFile()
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

// TestLogs prints the lines of the lobby and text asked for, including two of
// one millisecond.
func TestLogs(t *testing.T) {
	origin, queries := useReports(t, map[string]interface{ MarshalVT() ([]byte, error) }{
		"/api/mods/logs": &publish.LogsResponse{Entries: []*publish.LogEntry{
			{AtUnixMillis: 1000, LobbyId: "lobby-1", Version: "1.0.0", Line: "started"},
			{AtUnixMillis: 61000, LobbyId: "lobby-1", Version: "1.0.0", Line: "[perf] fine"},
			{AtUnixMillis: 61000, LobbyId: "lobby-1", Version: "1.0.0", Line: "[perf] slow"},
		}},
	})
	const want = "00:00:01Z [lobby-1 1.0.0] started\n00:01:01Z [lobby-1 1.0.0] [perf] fine\n00:01:01Z [lobby-1 1.0.0] [perf] slow\n"
	if text := printed(t, "logs", "--origin", origin, "--lobby", "lobby-1", "--grep", "perf", "demo"); text != want {
		t.Errorf("logs printed %q, want %q", text, want)
	}
	if got := strings.Join(*queries, " "); !strings.Contains(got, "lobby=lobby-1") || !strings.Contains(got, "slug=demo") || !strings.Contains(got, "perf") {
		t.Errorf("the service was asked for %q", got)
	}
	if text := printed(t, "--json", "logs", "--origin", origin, "demo"); !strings.Contains(text, "\"entries\"") {
		t.Errorf("logs printed %q for a program", text)
	}
}

// TestLogPrinter prints each entry once as the answers repeat and add to them,
// including entries of one millisecond.
func TestLogPrinter(t *testing.T) {
	// Name the entries an answer can hold; two differ only in their lobby.
	early := &publish.LogEntry{AtUnixMillis: 1000, Line: "early"}
	one := &publish.LogEntry{AtUnixMillis: 2000, LobbyId: "a", Line: "one"}
	other := &publish.LogEntry{AtUnixMillis: 2000, LobbyId: "b", Line: "one"}
	two := &publish.LogEntry{AtUnixMillis: 2000, LobbyId: "a", Line: "two"}
	late := &publish.LogEntry{AtUnixMillis: 3000, Line: "late"}

	// Read the answers one after another, as --follow does.
	var lp logPrinter
	for i, answer := range []struct {
		entries []*publish.LogEntry
		want    string
	}{
		{nil, ""},
		{[]*publish.LogEntry{early, one, two}, "00:00:01Z [ ] early\n00:00:02Z [a ] one\n00:00:02Z [a ] two\n"},
		{[]*publish.LogEntry{early, one, two}, ""},
		{[]*publish.LogEntry{early, other, two, one}, "00:00:02Z [b ] one\n"},
		{[]*publish.LogEntry{one, one, other, two}, "00:00:02Z [a ] one\n"},
		{[]*publish.LogEntry{two}, ""},
		{[]*publish.LogEntry{one, one, other, two, late, late}, "00:00:03Z [ ] late\n00:00:03Z [ ] late\n"},
		{[]*publish.LogEntry{one, one, other, two, late, late}, ""},
	} {
		var text bytes.Buffer
		if err := lp.print(&printer{stdout: &text}, answer.entries); err != nil {
			t.Fatal(err)
		}
		if text.String() != answer.want {
			t.Errorf("answer %d printed %q, want %q", i, text.String(), answer.want)
		}
	}

	// A program gets the same entries as JSON.
	var text bytes.Buffer
	lp = logPrinter{}
	if err := lp.print(&printer{stdout: &text, json: true}, []*publish.LogEntry{one, two}); err != nil {
		t.Fatal(err)
	}
	if strings.Count(text.String(), "\"line\"") != 2 {
		t.Errorf("printed %q for a program", text.String())
	}
}

// TestPerf asks for what the flags choose and prints a table for each part of
// the answer.
func TestPerf(t *testing.T) {
	// Answer with two releases, one minute and two host calls.
	origin, queries := useReports(t, map[string]interface{ MarshalVT() ([]byte, error) }{
		"/api/mods/perf": &publish.PerfResponse{
			Compare: []*publish.PerfBandSummary{
				{Band: "1-4", Version: "1.0.0", Minutes: 9, AvgFrameP50Ms: 2, AvgFrameP99Ms: 4.5, SkipRatePct: 1, PeakWasmMemoryBytes: 3 << 20},
			},
			Minutes: []*publish.PerfMinute{
				{AtUnixMillis: 1000, Version: "1.0.0", PlayerCount: 6, FrameP50Ms: 2, FrameP99Ms: 4, FrameMaxMs: 9, Skipped: 1, Frames: 3600, EngineWorkP99Ms: 3, Region: "ewr", HostClass: "fast"},
			},
			Calls: []*publish.PerfCallEntry{
				{Version: "1.0.0", Method: "get_field", Key: "m_iHealth", Calls: 12, Failed: 1},
				{Version: "1.0.0", Method: "log", Calls: 2, Refused: 2},
			},
		},
	})
	text := printed(t, "perf", "--origin", origin, "--release", "1.0.0", "--lobby", "lobby-1", "--compare", "1.0.0,1.0.1", "--calls", "demo")

	// Compare the tables without their padding.
	flat := strings.Join(strings.Fields(text), " ")
	for _, want := range []string{
		"1-4 1.0.0 9 2.00 4.50 1.0 3.0",
		"1970-01-01 00:00:01Z 1.0.0 6 2.0/ 4.0/ 9.0 1/3600 3.0 ewr fast",
		"HOST CALLS (top by count):",
		"1.0.0 12 calls (1 failed, 0 refused) get_field m_iHealth",
		"1.0.0 2 calls (0 failed, 2 refused) log",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("perf lacks %q:\n%s", want, text)
		}
	}
	const query = "calls=1&compare=1.0.0%2C1.0.1&lobby=lobby-1&release=1.0.0&since=6h&slug=demo"
	if len(*queries) != 1 || (*queries)[0] != query {
		t.Errorf("the service was asked for %q, want %q", *queries, query)
	}

	// A program gets the answer whole.
	if text := printed(t, "--json", "perf", "--origin", origin, "demo"); !strings.Contains(text, "\"get_field\"") {
		t.Errorf("perf printed %q for a program", text)
	}
	refused(t, "pass a mod slug", "perf", "--origin", origin)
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
	if text := printed(t, "--json", "problems", "--origin", origin, "demo"); !strings.Contains(text, "\"message\": \"boom\"") {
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
	if text := printed(t, "--json", "lobbies", "--origin", origin, "demo"); !strings.Contains(text, "\"lobby-1\"") {
		t.Errorf("lobbies printed %q for a program", text)
	}
}
