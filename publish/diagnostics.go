package publish

import (
	"context"
	"net/url"
)

const (
	diagnosticsPath = "/api/mods/diagnostics"
	perfPath        = "/api/mods/perf"
	lobbiesPath     = "/api/mods/lobbies"
	logsPath        = "/api/mods/logs"
)

// PerfQuery selects which performance telemetry to fetch for a mod.
type PerfQuery struct {
	Release string
	Lobby   string
	Since   string
	Compare string
	Calls   bool
}

// Diagnostics fetches a mod's crashes, failures, and slow-frame problems
// (with symbolicated hot stacks when available).
func (h *Hyperline) Diagnostics(ctx context.Context, slug string) (*DiagnosticsResponse, error) {
	q := url.Values{"slug": {slug}}
	out := &DiagnosticsResponse{}
	err := h.signed(ctx, get(diagnosticsPath+"?"+q.Encode()), out)
	out.clean()
	return out, err
}

// Perf fetches per-minute performance telemetry, optional player-band release
// comparisons, and optional top host-call counts for a mod.
func (h *Hyperline) Perf(ctx context.Context, slug string, query PerfQuery) (*PerfResponse, error) {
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
	q := logsQuery(lobby, grep)
	q.Set("slug", slug)
	out := &LogsResponse{}
	err := h.signed(ctx, get(logsPath+"?"+q.Encode()), out)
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
