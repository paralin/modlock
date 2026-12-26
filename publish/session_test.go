package publish

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pkg/errors"
)

// browser is an Output that signs in as a creator's browser does: it takes the
// page the command prints and calls back with a code.
type browser struct {
	// t is the running test.
	t *testing.T
	// challenge is the hash of the verifier the page named.
	challenge string
	// visit calls the page's callback.
	visit func(callback, state string)
	// printed holds everything printed.
	printed bytes.Buffer
}

// pagePattern finds the sign-in page in what the command prints.
var pagePattern = regexp.MustCompile(`https?://\S+/desktop/authorize\?\S+`)

// Write takes the page and visits its callback in the background, since the
// command listens only once it has printed the page.
func (b *browser) Write(text []byte) (int, error) {
	b.printed.Write(text)
	if page := pagePattern.Find(text); page != nil {
		parsed, err := url.Parse(string(page))
		if err != nil {
			b.t.Error(err)
			return len(text), nil
		}
		query := parsed.Query()
		b.challenge = query.Get("challenge")
		go b.visit(query.Get("callback"), query.Get("state"))
	}
	return len(text), nil
}

// saveSession saves a session for origin at path.
func saveSession(t *testing.T, path, origin, token string, expires time.Time) {
	t.Helper()
	if err := writePrivate(path, &Session{Origin: origin, Token: token, ExpiresAt: expires.UnixMilli()}); err != nil {
		t.Fatal(err)
	}
}

// TestSignIn signs in through the browser when the saved session is refused:
// it trades the code and the verifier the page's challenge hashes for a
// session, saves it privately, and sends the request again with it.
func TestSignIn(t *testing.T) {
	// Open no real browser.
	t.Setenv("PATH", "")

	// The browser first calls back with another attempt's state, which must
	// not end the sign-in.
	visitor := &browser{t: t}
	visitor.visit = func(callback, state string) {
		for _, attempt := range []struct {
			state, code string
			status      int
		}{{"stolen", "bad", http.StatusBadRequest}, {state, "", http.StatusBadRequest}, {state, "code-1", http.StatusOK}} {
			response, err := http.Get(callback + "?" + url.Values{"state": {attempt.state}, "code": {attempt.code}}.Encode())
			if err != nil {
				t.Error(err)
				return
			}
			response.Body.Close()
			if response.StatusCode != attempt.status {
				t.Errorf("the callback with state %q and code %q answered %s", attempt.state, attempt.code, response.Status)
			}
		}
	}

	// The service takes only the new session's token.
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/identity/desktop/exchange" {
			if r.Header.Get("Authorization") != "Bearer fresh" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			data, _ := (&LobbiesResponse{Lobbies: []*LiveLobby{{LobbyId: "lobby-1"}}}).MarshalVT()
			_, _ = w.Write(data)
			return
		}

		// Check that the verifier is the one the page's challenge hashes.
		body, _ := io.ReadAll(r.Body)
		exchange := &SignInExchange{}
		if err := exchange.UnmarshalVT(body); err != nil || exchange.GetCode() != "code-1" || r.Header.Get("Authorization") != "" {
			t.Errorf("exchanged %v, %v", exchange, err)
		}
		hash := sha256.Sum256([]byte(exchange.GetVerifier()))
		if got := base64.RawURLEncoding.EncodeToString(hash[:]); got != visitor.challenge {
			t.Errorf("the verifier hashes to %s, want the challenge %s", got, visitor.challenge)
		}
		data, _ := (&SignedIn{Token: "fresh", ExpiresAt: time.Now().Add(time.Hour).UnixMilli(), Account: &Account{DisplayName: "Ada"}}).MarshalVT()
		_, _ = w.Write(data)
	}))
	defer service.Close()

	// A refused session leads to one sign-in and the answer.
	h := &Hyperline{Origin: service.URL, SessionFile: filepath.Join(t.TempDir(), "kept", "session.json"), Output: visitor}
	saveSession(t, h.SessionFile, service.URL, "stale", time.Now().Add(time.Hour))
	lobbies, err := h.Lobbies(t.Context(), "demo")
	if err != nil || len(lobbies.GetLobbies()) != 1 {
		t.Fatalf("got %v, %v; want the lobby", lobbies, err)
	}
	if !strings.HasSuffix(visitor.printed.String(), "Signed in as Ada\n") {
		t.Errorf("printed %q, want who signed in", visitor.printed.String())
	}

	// The new session is saved for this user alone, until signing out.
	if saved := SavedSession(h.SessionFile, service.URL); saved.GetToken() != "fresh" || saved.GetName() != "Ada" {
		t.Errorf("saved %v, want Ada's session", saved)
	}
	if info, err := os.Stat(h.SessionFile); err != nil || info.Mode().Perm()&0o077 != 0 {
		t.Errorf("the session's file is %v, %v; want it private", info, err)
	}
	for range 2 {
		if err := h.SignOut(); err != nil {
			t.Fatal(err)
		}
	}
	if saved := SavedSession(h.SessionFile, service.URL); saved != nil {
		t.Errorf("signed out and still saved %v", saved)
	}
}

// TestSignInFails saves no session when the service refuses the code or
// answers without one, when the creator never signs in, and for a service that
// would not keep it private.
func TestSignInFails(t *testing.T) {
	// Answer the exchange as each case says.
	t.Setenv("PATH", "")
	visit := func(callback, state string) {
		if response, err := http.Get(callback + "?" + url.Values{"state": {state}, "code": {"code-1"}}.Encode()); err == nil {
			response.Body.Close()
		}
	}
	file := filepath.Join(t.TempDir(), "session.json")
	for want, status := range map[string]int{
		"the sign-in returned no session": http.StatusOK,
		"finish the sign-in":              http.StatusForbidden,
	} {
		service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
		h := &Hyperline{Origin: service.URL, SessionFile: file, Output: &browser{t: t, visit: visit}}
		if session, err := h.SignIn(t.Context()); session != nil || err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("status %d: got %v, %v; want %q", status, session, err, want)
		}
		service.Close()
	}

	// A canceled wait ends the sign-in.
	ctx, cancel := context.WithCancel(t.Context())
	h := &Hyperline{Origin: "http://127.0.0.1:1", SessionFile: file, Output: &browser{t: t, visit: func(string, string) { cancel() }}}
	if _, err := h.SignIn(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want canceled", err)
	}

	// Plain HTTP to another machine is refused before a browser opens.
	h.Origin = "http://example.com"
	if _, err := h.SignIn(t.Context()); err == nil || !strings.Contains(err.Error(), "must use https") {
		t.Errorf("got %v, want https", err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("a failed sign-in saved a session: %v", err)
	}
}

// TestTakeCode refuses a second use of a sign-in link.
func TestTakeCode(t *testing.T) {
	// Accept the first valid callback and refuse wrong paths and later uses.
	codes := make(chan string, 1)
	handler := takeCode("state", codes)
	for _, test := range []struct {
		target string
		status int
	}{
		{"/other?state=state&code=a", http.StatusBadRequest},
		{"/callback?state=state&code=b", http.StatusOK},
		{"/callback?state=state&code=c", http.StatusConflict},
	} {
		response := httptest.NewRecorder()
		handler(response, httptest.NewRequest(http.MethodGet, test.target, nil))
		if response.Code != test.status {
			t.Errorf("%s answered %d, want %d", test.target, response.Code, test.status)
		}
	}
	if code := <-codes; code != "b" {
		t.Errorf("took the code %q, want the first", code)
	}
}

// TestSavedSession reads only a session that still signs in to its origin.
func TestSavedSession(t *testing.T) {
	// Save one of each kind.
	path := filepath.Join(t.TempDir(), "session.json")
	later := time.Now().Add(time.Hour)
	for name, test := range map[string]struct {
		origin, token string
		expires       time.Time
		ok            bool
	}{
		"valid":          {DefaultOrigin, "token", later, true},
		"expired":        {DefaultOrigin, "token", time.Now().Add(-time.Second), false},
		"another origin": {"https://example.com", "token", later, false},
		"no token":       {DefaultOrigin, "", later, false},
	} {
		saveSession(t, path, test.origin, test.token, test.expires)
		if saved := SavedSession(path, DefaultOrigin); (saved != nil) != test.ok {
			t.Errorf("%s: read %v, want ok %v", name, saved, test.ok)
		}
	}

	// A file that does not decode holds none.
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if saved := SavedSession(path, DefaultOrigin); saved != nil {
		t.Errorf("read %v from a broken file", saved)
	}
}

// TestWatchSession reports the session's state once the watch is in place and
// after the file is written or removed, and ends with its context.
func TestWatchSession(t *testing.T) {
	// Watch a directory that does not exist yet.
	path := filepath.Join(t.TempDir(), "state", "session.json")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	saved, ended := make(chan bool, 16), make(chan error, 1)
	go func() {
		ended <- WatchSession(ctx, path, func() { saved <- SavedSession(path, DefaultOrigin) != nil })
	}()
	await := func(want bool) {
		t.Helper()
		for {
			select {
			case got := <-saved:
				if got == want {
					return
				}
			case err := <-ended:
				t.Fatalf("the watch ended before it saw saved %v: %v", want, err)
			}
		}
	}

	// See the session come and go.
	await(false)
	saveSession(t, path, DefaultOrigin, "token", time.Now().Add(time.Hour))
	await(true)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	await(false)
	cancel()
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Errorf("ended with %v, want canceled", err)
	}
}
