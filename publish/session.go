package publish

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/pkg/errors"
)

// exchangePath trades the code of a browser sign-in for a session.
const exchangePath = "/api/identity/desktop/exchange"

// signInTimeout is how long the creator has to finish signing in.
const signInTimeout = 5 * time.Minute

// SavedSession returns the session saved at path for origin, or nil when
// none is saved, it is for another origin, or it has expired.
func SavedSession(path, origin string) *Session {
	saved := &Session{}
	data, err := os.ReadFile(path)
	if err != nil || saved.UnmarshalJSON(data) != nil || !usable(saved, origin) {
		return nil
	}
	return saved
}

// usable reports whether session signs in to origin and has not expired.
func usable(session *Session, origin string) bool {
	return session.GetOrigin() == origin && session.GetToken() != "" && session.GetExpiresAt() > time.Now().UnixMilli()
}

// token returns the saved session's credential, signing in when it is
// missing, expired, from another origin, or refused. A given session is used
// or fails.
func (h *Hyperline) token(ctx context.Context, refused bool) (string, error) {
	// Use a given session alone.
	if h.Session != nil {
		if refused || !usable(h.Session, h.Origin) {
			return "", errors.Errorf("the given sign-in is not valid for %s", h.Origin)
		}
		return h.Session.GetToken(), nil
	}

	// Reuse the saved session while the service still takes it.
	if saved := SavedSession(h.SessionFile, h.Origin); saved != nil && !refused {
		return saved.GetToken(), nil
	}
	session, err := h.SignIn(ctx)
	if err != nil {
		return "", err
	}
	return session.GetToken(), nil
}

// SignIn signs the creator in through the browser and saves the session for
// every later command, replacing any saved one.
func (h *Hyperline) SignIn(ctx context.Context) (*Session, error) {
	// Sign in only to a service that keeps the session private.
	if err := CheckOrigin(h.Origin); err != nil {
		return nil, err
	}

	// Sign in, then save the session beside modlock's other state.
	session, err := h.signIn(ctx)
	if err != nil {
		return nil, err
	}
	if err := writePrivate(h.SessionFile, session); err != nil {
		return nil, errors.Wrap(err, "save the sign-in")
	}
	return session, nil
}

// SignOut removes the saved session. Signing out when signed out does nothing.
func (h *Hyperline) SignOut() error {
	if err := os.Remove(h.SessionFile); err != nil && !os.IsNotExist(err) {
		return errors.Wrap(err, "remove the sign-in")
	}
	return nil
}

// signIn signs the creator in through the browser and returns the session. The
// verifier proves to the service that the code came back to this attempt.
func (h *Hyperline) signIn(ctx context.Context) (*Session, error) {
	// Get a code from the browser.
	ctx, cancel := context.WithTimeout(ctx, signInTimeout)
	defer cancel()
	verifier := randomToken()
	code, err := h.authorize(ctx, verifier)
	if err != nil {
		return nil, err
	}

	// Trade the code and verifier for a session.
	exchange, err := (&SignInExchange{Code: code, Verifier: verifier}).MarshalVT()
	if err != nil {
		return nil, err
	}
	signedIn := &SignedIn{}
	if err := h.call(ctx, post(exchangePath, exchange), signedIn); err != nil {
		return nil, errors.Wrap(err, "finish the sign-in")
	}
	if signedIn.GetToken() == "" {
		return nil, errors.New("the sign-in returned no session")
	}
	_, _ = io.WriteString(h.Output, "Signed in as "+signedIn.GetAccount().GetDisplayName()+"\n")
	return &Session{
		Origin:    h.Origin,
		Token:     signedIn.GetToken(),
		ExpiresAt: signedIn.GetExpiresAt(),
		Name:      signedIn.GetAccount().GetDisplayName(),
	}, nil
}

// authorize sends the creator to the service's sign-in page, naming verifier's
// hash, and returns the code the page hands back to a loopback listener. A
// one-use state binds the callback to this attempt.
func (h *Hyperline) authorize(ctx context.Context, verifier string) (string, error) {
	// Listen on loopback for the callback.
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", errors.Wrap(err, "listen for the sign-in")
	}
	defer listener.Close()
	state := randomToken()
	codes := make(chan string, 1)
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: takeCode(state, codes)}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()

	// Send the creator to the sign-in page, and print it in case no browser
	// opens.
	challenge := sha256.Sum256([]byte(verifier))
	page := h.Origin + "/desktop/authorize?" + url.Values{
		"callback":  {"http://" + listener.Addr().String() + "/callback"},
		"challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"state":     {state},
	}.Encode()
	_, _ = io.WriteString(h.Output, "Sign in to "+h.Origin+" in your browser:\n  "+page+"\n")
	_ = openURL(page)
	select {
	case code := <-codes:
		return code, nil
	case <-ctx.Done():
		return "", errors.Wrap(ctx.Err(), "wait for the sign-in")
	}
}

// takeCode returns the handler that sends codes the code of the first callback
// carrying state, and refuses every other request.
func takeCode(state string, codes chan<- string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		values := r.URL.Query()
		if r.URL.Path != "/callback" || subtle.ConstantTimeCompare([]byte(values.Get("state")), []byte(state)) != 1 || values.Get("code") == "" {
			http.Error(w, "This sign-in link is not for this modlock. Start publishing again.", http.StatusBadRequest)
			return
		}
		select {
		case codes <- values.Get("code"):
			_, _ = io.WriteString(w, "Signed in. Return to modlock; you can close this tab.\n")
		default:
			http.Error(w, "This sign-in link was already used.", http.StatusConflict)
		}
	}
}

// randomToken returns 256 random bits, URL-safe.
func randomToken() string {
	var token [32]byte
	_, _ = rand.Read(token[:])
	return base64.RawURLEncoding.EncodeToString(token[:])
}

// openURL opens page in the creator's browser.
func openURL(page string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", page).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", page).Start()
	default:
		return exec.Command("xdg-open", page).Start()
	}
}

// sessionSettle is how long the session file stays unchanged before
// WatchSession reports it. A program that truncates the file before it writes
// it, as earlier releases of modlock do, would otherwise be read halfway.
const sessionSettle = 50 * time.Millisecond

// WatchSession calls changed after the saved session at path is written or
// removed, once per burst of changes, until ctx ends. It watches the file's
// directory, creating it, so a session saved later is seen too. It also calls
// changed once the watch is in place, since the file may have changed before
// it was.
func WatchSession(ctx context.Context, path string, changed func()) error {
	// Watch the directory, which outlives the file.
	path = filepath.Clean(path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return errors.Wrap(err, "watch the saved sign-in")
	}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return errors.Wrap(err, "watch the saved sign-in")
	}
	defer watcher.Close()
	if err := watcher.Add(filepath.Dir(path)); err != nil {
		return errors.Wrap(err, "watch the saved sign-in")
	}

	// Report each burst on the file once it settles, starting with whatever
	// changed before the watch.
	timer := time.NewTimer(0)
	for {
		select {
		case <-ctx.Done():
			return context.Canceled
		case err := <-watcher.Errors:
			// Lost events may include the file's, so read it again; any
			// other failure ends the watch.
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				timer.Reset(sessionSettle)
				continue
			}
			return errors.Wrap(err, "watch the saved sign-in")
		case event := <-watcher.Events:
			if filepath.Clean(event.Name) == path {
				timer.Reset(sessionSettle)
			}
		case <-timer.C:
			changed()
		}
	}
}
