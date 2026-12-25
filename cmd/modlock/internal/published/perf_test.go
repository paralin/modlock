package published

import (
	"strings"
	"testing"

	"github.com/paralin/modlock/publish"
)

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
	if text := printed(t, "--json", "perf", "--origin", origin, "demo"); !strings.Contains(text, `"get_field"`) {
		t.Errorf("perf printed %q for a program", text)
	}
	refused(t, "pass a mod slug", "perf", "--origin", origin)
}
