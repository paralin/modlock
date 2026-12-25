package publish

import (
	"context"
	"net/url"
)

const (
	// diagnosticsPath lists a mod's problems.
	diagnosticsPath = "/api/mods/diagnostics"
	// perfPath reads a mod's performance telemetry.
	perfPath = "/api/mods/perf"
	// lobbiesPath lists a mod's active lobbies.
	lobbiesPath = "/api/mods/lobbies"
	// logsPath reads a mod's log lines.
	logsPath = "/api/mods/logs"
)

// PerfQuery selects which performance telemetry to fetch for a mod.
type PerfQuery struct {
	// Release reads one release version alone, unless it is empty.
	Release string
	// Lobby reads one lobby alone, unless it is empty.
	Lobby string
	// Since is how far back to read, such as 6h.
	Since string
	// Compare names two releases to compare, such as 1.0.102,1.0.104, unless
	// it is empty.
	Compare string
	// Calls asks for the host call counts too.
	Calls bool
}

// Diagnostics fetches a mod's crashes, failures, and slow-frame problems
// (with symbolicated hot stacks when available).
func (h *Hyperline) Diagnostics(ctx context.Context, slug string) (*DiagnosticsResponse, error) {
	// Ask for the mod's problems.
	q := url.Values{"slug": {slug}}
	out := &DiagnosticsResponse{}
	err := h.signed(ctx, get(diagnosticsPath+"?"+q.Encode()), out)

	// Mods and players write the text, so clean what arrived.
	out.clean()
	return out, err
}

// Perf fetches per-minute performance telemetry, optional player-band release
// comparisons, and optional top host-call counts for a mod.
func (h *Hyperline) Perf(ctx context.Context, slug string, query PerfQuery) (*PerfResponse, error) {
	// Name only the filters that are set.
	q := url.Values{"slug": {slug}}
	if query.Release != "" {
		q.Set("release", query.Release)
	}
	if query.Lobby != "" {
		q.Set("lobby", query.Lobby)
	}
	if query.Since != "" {
		q.Set("since", query.Since)
	}
	if query.Compare != "" {
		q.Set("compare", query.Compare)
	}
	if query.Calls {
		q.Set("calls", "1")
	}

	// Ask for the telemetry.
	out := &PerfResponse{}
	return out, h.signed(ctx, get(perfPath+"?"+q.Encode()), out)
}

// Lobbies lists currently active lobbies of a mod without player PII.
func (h *Hyperline) Lobbies(ctx context.Context, slug string) (*LobbiesResponse, error) {
	q := url.Values{"slug": {slug}}
	out := &LobbiesResponse{}
	return out, h.signed(ctx, get(lobbiesPath+"?"+q.Encode()), out)
}

// Logs fetches recent PII-scrubbed mod log and [perf] lines for a mod.
func (h *Hyperline) Logs(ctx context.Context, slug, lobby, grep string) (*LogsResponse, error) {
	// Ask for the mod's lines.
	q := logsQuery(lobby, grep)
	q.Set("slug", slug)
	out := &LogsResponse{}
	err := h.signed(ctx, get(logsPath+"?"+q.Encode()), out)

	// Mods and players write the text, so clean what arrived.
	out.clean()
	return out, err
}

// logsQuery asks for log lines from one lobby or with one substring, when they
// are not empty.
func logsQuery(lobby, grep string) url.Values {
	q := url.Values{}
	if lobby != "" {
		q.Set("lobby", lobby)
	}
	if grep != "" {
		q.Set("grep", grep)
	}
	return q
}
