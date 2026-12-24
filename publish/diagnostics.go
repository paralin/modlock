package publish

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// Where the service answers a mod's developer about the mod.
const (
	diagnosticsPath = "/api/mods/diagnostics"
	perfPath        = "/api/mods/perf"
	lobbiesPath     = "/api/mods/lobbies"
	logsPath        = "/api/mods/logs"
)

// readClient reads a developer's answers, which are small and quick.
var readClient = &http.Client{Timeout: 30 * time.Second}

// PerfQuery selects which performance telemetry to fetch for a mod.
type PerfQuery struct {
	// Release keeps one version's minutes, or empty for every version.
	Release string
	// Lobby keeps one lobby's minutes, or empty for every lobby.
	Lobby string
	// Since is how far back to read, such as 6h, or empty for the service's
	// default.
	Since string
	// Compare names two versions to set side by side by player count, such as
	// 1.0.102,1.0.104, or is empty.
	Compare string
	// Calls asks for the mod's top host calls too.
	Calls bool
}

// Diagnostics fetches a mod's crashes, failures, and slow-frame problems
// (with symbolicated hot stacks when available).
func (h *Hyperline) Diagnostics(ctx context.Context, slug string) (*DiagnosticsResponse, error) {
	out := &DiagnosticsResponse{}
	return out, h.read(ctx, diagnosticsPath, slug, nil, out)
}

// Perf fetches per-minute performance telemetry, optional player-band release
// comparisons, and optional top host-call counts for a mod.
func (h *Hyperline) Perf(ctx context.Context, slug string, query PerfQuery) (*PerfResponse, error) {
	calls := ""
	if query.Calls {
		calls = "1"
	}
	out := &PerfResponse{}
	return out, h.read(ctx, perfPath, slug, map[string]string{
		"release": query.Release, "lobby": query.Lobby, "since": query.Since, "compare": query.Compare, "calls": calls,
	}, out)
}

// Lobbies lists currently active lobbies of a mod without player PII.
func (h *Hyperline) Lobbies(ctx context.Context, slug string) (*LobbiesResponse, error) {
	out := &LobbiesResponse{}
	return out, h.read(ctx, lobbiesPath, slug, nil, out)
}

// Logs fetches recent PII-scrubbed mod log and [perf] lines for a mod.
func (h *Hyperline) Logs(ctx context.Context, slug, lobby, grep string) (*LogsResponse, error) {
	out := &LogsResponse{}
	return out, h.read(ctx, logsPath, slug, map[string]string{"lobby": lobby, "grep": grep}, out)
}

// read asks path about the mod slug with each parameter that is set, signing
// in when no saved session is valid, and decodes the answer into out.
func (h *Hyperline) read(ctx context.Context, path, slug string, params map[string]string, out message) error {
	query := url.Values{"slug": {slug}}
	for name, value := range params {
		if value != "" {
			query.Set(name, value)
		}
	}
	return h.signed(ctx, func(token string) error {
		return h.request(ctx, readClient, http.MethodGet, path+"?"+query.Encode(), token, nil, out)
	})
}
