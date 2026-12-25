package published

import (
	"strings"
	"testing"

	"github.com/paralin/modlock/publish"
)

// TestLogs prints the lines of the lobby and text asked for.
func TestLogs(t *testing.T) {
	origin, queries := useReports(t, map[string]interface{ MarshalVT() ([]byte, error) }{
		"/api/mods/logs": &publish.LogsResponse{Entries: []*publish.LogEntry{
			{AtUnixMillis: 1000, LobbyId: "lobby-1", Version: "1.0.0", Line: "started"},
			{AtUnixMillis: 61000, LobbyId: "lobby-1", Version: "1.0.0", Line: "[perf] fine"},
		}},
	})
	const want = "00:00:01Z [lobby-1 1.0.0] started\n00:01:01Z [lobby-1 1.0.0] [perf] fine\n"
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

// TestPrintLogs prints only the lines later than the last, and remembers the
// latest.
func TestPrintLogs(t *testing.T) {
	entries := []*publish.LogEntry{{AtUnixMillis: 1000, Line: "old"}, {AtUnixMillis: 2000, Line: "new"}}
	var text strings.Builder
	if last := printLogs(&text, entries, 1000, false); last != 2000 || text.String() != "00:00:02Z [ ] new\n" {
		t.Errorf("printed %q up to %d", text.String(), last)
	}
	text.Reset()
	if last := printLogs(&text, entries, 2000, true); last != 2000 || text.Len() != 0 {
		t.Errorf("printed %q again up to %d", text.String(), last)
	}
	if last := printLogs(&text, entries, 0, true); last != 2000 || strings.Count(text.String(), `"line"`) != 2 {
		t.Errorf("printed %q up to %d for a program", text.String(), last)
	}
}
