package published

import (
	"strings"
	"testing"

	"github.com/paralin/modlock/publish"
)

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
	if text := printed(t, "--json", "logs", "--origin", origin, "demo"); !strings.Contains(text, `"entries"`) {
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
	var printer logPrinter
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
		var text strings.Builder
		printer.print(&text, answer.entries, false)
		if text.String() != answer.want {
			t.Errorf("answer %d printed %q, want %q", i, text.String(), answer.want)
		}
	}

	// A program gets the same entries as JSON.
	var text strings.Builder
	printer = logPrinter{}
	printer.print(&text, []*publish.LogEntry{one, two}, true)
	if strings.Count(text.String(), `"line"`) != 2 {
		t.Errorf("printed %q for a program", text.String())
	}
}
