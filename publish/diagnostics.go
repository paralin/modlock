package publish

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/pkg/errors"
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
	return out, h.signedGet(ctx, diagnosticsPath+"?"+q.Encode(), out)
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
	return out, h.signedGet(ctx, perfPath+"?"+q.Encode(), out)
}

// Lobbies lists currently active lobbies of a mod without player PII.
func (h *Hyperline) Lobbies(ctx context.Context, slug string) (*LobbiesResponse, error) {
	q := url.Values{"slug": {slug}}
	out := &LobbiesResponse{}
	return out, h.signedGet(ctx, lobbiesPath+"?"+q.Encode(), out)
}

// Logs fetches recent PII-scrubbed mod log and [perf] lines for a mod.
func (h *Hyperline) Logs(ctx context.Context, slug, lobby, grep string) (*LogsResponse, error) {
	q := url.Values{"slug": {slug}}
	if lobby != "" {
		q.Set("lobby", lobby)
	}
	if grep != "" {
		q.Set("grep", grep)
	}
	out := &LogsResponse{}
	return out, h.signedGet(ctx, logsPath+"?"+q.Encode(), out)
}

// signedGet sends an authenticated GET request to path, signing in once if the
// saved session was refused.
func (h *Hyperline) signedGet(ctx context.Context, path string, out interface{ UnmarshalVT([]byte) error }) error {
	if err := checkOrigin(h.Origin); err != nil {
		return err
	}
	token, err := h.token(ctx, false)
	if err != nil {
		return err
	}
	err = h.get(ctx, path, token, out)
	if errors.Is(err, errSignIn) {
		if token, err = h.token(ctx, true); err != nil {
			return err
		}
		err = h.get(ctx, path, token, out)
	}
	return err
}

// get issues one GET request and unmarshals its protobuf response into out.
func (h *Hyperline) get(ctx context.Context, path, token string, out interface{ UnmarshalVT([]byte) error }) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, h.Origin+path, nil)
	if err != nil {
		return err
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return errors.Wrap(err, "reach "+h.Origin)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return errors.Wrap(err, "read response from "+h.Origin)
	}
	if len(data) > maxResponseBytes {
		return errors.New("response exceeded 1 MiB")
	}
	if response.StatusCode == http.StatusUnauthorized {
		return errSignIn
	}
	if response.StatusCode != http.StatusOK {
		failure := &Error{}
		if failure.UnmarshalVT(data) == nil && failure.GetMessage() != "" {
			return errors.New(failure.GetMessage())
		}
		return errors.Errorf("%s answered %s", h.Origin, response.Status)
	}
	return errors.Wrap(out.UnmarshalVT(data), "decode response from "+h.Origin)
}
