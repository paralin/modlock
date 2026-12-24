package publish

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/paralin/modlock/src/wasm"
)

// TestPublish uploads a mod, its map and its client content with a saved session and reads back
// the service's answer and its refusals.
func TestPublish(t *testing.T) {
	// Lay out a built mod with a map, client content and a log that must
	// stay out.
	dir := t.TempDir()
	for _, sub := range []string{"maps", "panorama/layout/hello-1.0.0", "native"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{
		"mod.json": "{}", "mod.wasm": "module", "server.log": "log", "maps/hl_court.vpk": "map",
		"panorama/layout/hello-1.0.0/panel.vxml_c": "layout", "native/step.wasm": "step",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mod := &Mod{Dir: dir, Manifest: &wasm.Manifest{Slug: "hello", Version: "1.0.0", Entry: "mod.wasm", Map: "hl_court"}, Notes: "Faster rounds"}

	// Serve the release endpoint, recording what each upload carried.
	var uploaded []string
	var notes, prerelease string
	refuse := false
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Refuse any other path or session.
		if r.URL.Path != releasesPath || r.Header.Get("Authorization") != "Bearer saved" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		// Record the upload, then answer with a refusal or the release.
		uploaded = tarNames(t, r.Body)
		notes = r.URL.Query().Get("notes")
		prerelease = r.URL.Query().Get("prerelease")
		if refuse {
			data, _ := (&Error{Code: "invalid", Message: "the version 1.0.0 is already published"}).MarshalVT()
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write(data)
			return
		}
		data, _ := (&Release{Slug: "hello", Version: "1.0.0", ReviewState: ReviewState_REVIEW_STATE_APPROVED, Prerelease: prerelease == "1"}).MarshalVT()
		_, _ = w.Write(data)
	}))
	defer service.Close()

	// Save a valid session for the service.
	sessionFile := filepath.Join(t.TempDir(), "session.json")
	saved, _ := (&Session{Origin: service.URL, Token: "saved", ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}).MarshalJSON()
	if err := os.WriteFile(sessionFile, saved, 0o600); err != nil {
		t.Fatal(err)
	}
	hyperline := &Hyperline{Origin: service.URL, SessionFile: sessionFile, Output: io.Discard}

	// Publish once and check what the service received.
	release, err := hyperline.Publish(context.Background(), mod)
	if err != nil {
		t.Fatal(err)
	}
	if release.GetReviewState() != ReviewState_REVIEW_STATE_APPROVED {
		t.Errorf("review state %v, want approved", release.GetReviewState())
	}
	if !slices.Equal(uploaded, []string{"mod.json", "mod.wasm", "maps/hl_court.vpk", "panorama/layout/hello-1.0.0/panel.vxml_c", "native/step.wasm"}) {
		t.Errorf("uploaded %v, want the manifest, entry, map, content and native modules only", uploaded)
	}
	if notes != mod.Notes {
		t.Errorf("notes %q, want %q", notes, mod.Notes)
	}
	if prerelease != "" {
		t.Errorf("a release asked for prerelease %q", prerelease)
	}

	// A prerelease asks for one.
	mod.Prerelease = true
	if release, err := hyperline.Publish(context.Background(), mod); err != nil || prerelease != "1" || !release.GetPrerelease() {
		t.Errorf("a prerelease asked for prerelease %q and got %v: %v", prerelease, release, err)
	}
	mod.Prerelease = false

	// A given session is used alone: a refused, expired or foreign one fails
	// instead of reading the saved session or opening a browser.
	later := time.Now().Add(time.Hour).UnixMilli()
	given := &Hyperline{Origin: service.URL, SessionFile: sessionFile, Output: io.Discard}
	for _, c := range []struct {
		session *Session
		ok      bool
	}{
		{&Session{Origin: service.URL, Token: "saved", ExpiresAt: later}, true},
		{&Session{Origin: service.URL, Token: "refused", ExpiresAt: later}, false},
		{&Session{Origin: service.URL, Token: "saved", ExpiresAt: 1}, false},
		{&Session{Origin: DefaultOrigin, Token: "saved", ExpiresAt: later}, false},
	} {
		given.Session = c.session
		if _, err := given.Publish(context.Background(), mod); (err == nil) != c.ok {
			t.Errorf("publishing with the given session %v returned %v, want ok %v", c.session, err, c.ok)
		}
	}

	// A refusal returns the service's message.
	refuse = true
	if _, err := hyperline.Publish(context.Background(), mod); err == nil || err.Error() != "the version 1.0.0 is already published" {
		t.Errorf("refusal %v, want the service's message", err)
	}
}

// TestCheckOrigin accepts HTTPS and loopback HTTP only.
func TestCheckOrigin(t *testing.T) {
	for origin, ok := range map[string]bool{
		"https://hyperline.gg":      true,
		"http://127.0.0.1:8080":     true,
		"http://hyperline.gg":       false,
		"https://hyperline.gg/api":  false,
		"https://user@hyperline.gg": false,
	} {
		if err := checkOrigin(origin); (err == nil) != ok {
			t.Errorf("checkOrigin(%q) = %v", origin, err)
		}
	}
}

// tarNames lists the files in a gzip-compressed tar.
func tarNames(t *testing.T, body io.Reader) []string {
	// Open the gzip stream, then read each header to its end.
	t.Helper()
	compressed, err := gzip.NewReader(body)
	if err != nil {
		t.Fatal(err)
	}
	archive := tar.NewReader(compressed)
	var names []string
	for {
		header, err := archive.Next()
		if err == io.EOF {
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, header.Name)
	}
}

// TestCallService sends a call with the saved session only, and reads back the
// service's answer and its refusals without ever signing in.
func TestCallService(t *testing.T) {
	// Serve the call endpoint, refusing any other session.
	var got *ServiceCall
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Refuse any other path or session.
		if r.URL.Path != serviceCallPath || r.Header.Get("Authorization") != "Bearer saved" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		// Record the call, then refuse another mod or answer.
		body, _ := io.ReadAll(r.Body)
		got = &ServiceCall{}
		if err := got.UnmarshalVT(body); err != nil {
			t.Error(err)
		}
		if got.GetMod() != "arena" {
			data, _ := (&Error{Code: "forbidden", Message: "this account cannot call that service"}).MarshalVT()
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write(data)
			return
		}
		data, _ := (&ServiceAnswer{Payload: []byte(`{"drills":[]}`)}).MarshalVT()
		_, _ = w.Write(data)
	}))
	defer service.Close()
	call := &ServiceCall{Mod: "arena", Service: "Drills", Method: "ListDrills", Payload: []byte("{}")}

	// With no saved session the call fails before it is sent.
	sessionFile := filepath.Join(t.TempDir(), "session.json")
	hyperline := &Hyperline{Origin: service.URL, SessionFile: sessionFile, Output: io.Discard}
	if _, err := hyperline.CallService(t.Context(), call); err == nil || got != nil {
		t.Fatalf("no session: err %v, sent %v", err, got)
	}

	// A refused session asks for a new sign-in rather than making one.
	save := func(token string) {
		saved, _ := (&Session{Origin: service.URL, Token: token, ExpiresAt: time.Now().Add(time.Hour).UnixMilli()}).MarshalJSON()
		if err := os.WriteFile(sessionFile, saved, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	save("stale")
	if _, err := hyperline.CallService(t.Context(), call); err == nil || err.Error() != "you need to sign in to "+service.URL+" again; sign in with modlock login" {
		t.Fatalf("stale session: %v", err)
	}

	// The saved session's call reaches the service and returns its reply.
	save("saved")
	payload, err := hyperline.CallService(t.Context(), call)
	if err != nil || string(payload) != `{"drills":[]}` {
		t.Fatalf("answered %q, %v", payload, err)
	}
	if got.GetService() != "Drills" || got.GetMethod() != "ListDrills" || string(got.GetPayload()) != "{}" {
		t.Errorf("the service got %v", got)
	}

	// A refusal returns the service's explanation.
	other := &ServiceCall{Mod: "other", Service: "Drills", Method: "ListDrills"}
	if _, err := hyperline.CallService(t.Context(), other); err == nil || err.Error() != "this account cannot call that service" {
		t.Errorf("refused call: %v", err)
	}

	// Another origin is refused before any session is read.
	if _, err := (&Hyperline{Origin: "http://example.com", SessionFile: sessionFile}).CallService(t.Context(), call); err == nil {
		t.Error("a plain http origin was used")
	}
}

func TestPackTarIncludesSymbolSidecarsButFilesExcludesThem(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"mod.json":              `{"slug":"demo","version":"0.1.0","entry":"mod.js"}`,
		"mod.js":                `console.log("hi")`,
		"mod.js.map":            `{"version":3,"sources":["main.ts"],"mappings":"AAAA"}`,
		"mod.wasm.symbols.json": `{"1":"Game_frame"}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mod := &Mod{Dir: dir, Manifest: &wasm.Manifest{Slug: "demo", Version: "0.1.0", Entry: "mod.js"}}
	shipped, err := mod.Files()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range shipped {
		if name == "mod.js.map" || name == "mod.wasm.symbols.json" {
			t.Fatalf("player Files() must not include private sidecar %s", name)
		}
	}
	if len(mod.SymbolFiles()) != 2 {
		t.Fatalf("SymbolFiles() = %v, want 2 sidecars", mod.SymbolFiles())
	}
	body, err := packTar(mod)
	if err != nil {
		t.Fatal(err)
	}
	gz, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	got := map[string]bool{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got[h.Name] = true
	}
	if !got["mod.js.map"] || !got["mod.wasm.symbols.json"] {
		t.Fatalf("packTar missing sidecars: %v", got)
	}
}

// TestFilesListsMapsOnce lists the played map's files once and the scene
// maps beside them, which the content addon carries.
func TestFilesListsMapsOnce(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"mod.json", "mod.js", "maps/hl_arena.vpk", "maps/hl_arena.bsp", "maps/scene-demo/board.vpk"} {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mod := &Mod{Dir: dir, Manifest: &wasm.Manifest{Slug: "demo", Version: "0.1.0", Entry: "mod.js", Map: "hl_arena"}}
	shipped, err := mod.Files()
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(shipped)
	want := []string{"maps/hl_arena.bsp", "maps/hl_arena.vpk", "maps/scene-demo/board.vpk", "mod.js", "mod.json"}
	if !slices.Equal(shipped, want) {
		t.Fatalf("Files() = %v, want %v", shipped, want)
	}
}
