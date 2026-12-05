package publish

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHyperlineDiagnosticsPerfLobbiesAndLogs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var out []byte
		switch r.URL.Path {
		case diagnosticsPath:
			out, _ = (&DiagnosticsResponse{
				Problems: []*Problem{{Mod: "prophunt", Version: "1.0.104", Slow: true, WorstMs: 25, Message: "Its own code made frames slow"}},
			}).MarshalVT()
		case perfPath:
			out, _ = (&PerfResponse{
				Minutes: []*PerfMinute{{Mod: "prophunt", Version: "1.0.104", PlayerCount: 18, FrameP99Ms: 6.2}},
				Compare: []*PerfBandSummary{{Version: "1.0.104", Band: "13-20", AvgFrameP99Ms: 6.2}},
				Calls:   []*PerfCallEntry{{Version: "1.0.104", Method: "Pawns", Calls: 3840}},
			}).MarshalVT()
		case lobbiesPath:
			out, _ = (&LobbiesResponse{
				Lobbies: []*LiveLobby{{LobbyId: "lobby-1", Version: "1.0.104", PlayerCount: 18}},
			}).MarshalVT()
		case logsPath:
			out, _ = (&LogsResponse{
				Entries: []*LogEntry{{AtUnixMillis: 1000, LobbyId: "lobby-1", Version: "1.0.104", Line: "[perf] ok"}},
			}).MarshalVT()
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(out)
	}))
	defer server.Close()

	sessionFile := filepath.Join(t.TempDir(), "session.json")
	rawSession, err := (&Session{Origin: server.URL, Token: "tok", ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}).MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sessionFile, rawSession, 0o600); err != nil {
		t.Fatal(err)
	}
	h := &Hyperline{Origin: server.URL, SessionFile: sessionFile}

	diag, err := h.Diagnostics(t.Context(), "prophunt")
	if err != nil || len(diag.GetProblems()) != 1 || diag.GetProblems()[0].GetWorstMs() != 25 {
		t.Fatalf("Diagnostics = %+v, %v", diag, err)
	}
	perf, err := h.Perf(t.Context(), "prophunt", PerfQuery{Compare: "1.0.102,1.0.104", Calls: true})
	if err != nil || len(perf.GetMinutes()) != 1 || len(perf.GetCalls()) != 1 {
		t.Fatalf("Perf = %+v, %v", perf, err)
	}
	lobbies, err := h.Lobbies(t.Context(), "prophunt")
	if err != nil || len(lobbies.GetLobbies()) != 1 {
		t.Fatalf("Lobbies = %+v, %v", lobbies, err)
	}
	logs, err := h.Logs(t.Context(), "prophunt", "lobby-1", "perf")
	if err != nil || len(logs.GetEntries()) != 1 {
		t.Fatalf("Logs = %+v, %v", logs, err)
	}
}
