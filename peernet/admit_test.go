package peernet

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aperturerobotics/go-websocket"
	"github.com/pkg/errors"
	"github.com/paralin/modlock/publish"
	"github.com/s4wave/spacewave/net/crypto"
)

// TestAdmissionWatchesTheSavedSignIn follows the session file with no call
// into the admission: a sign-in saved after start admits, a removed one
// closes the socket, a refused one pauses until another is saved, and an
// expiring one signs out at its expiry.
func TestAdmissionWatchesTheSavedSignIn(t *testing.T) {
	// The service admits a token that starts with "good" and refuses any
	// other.
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	closed := make(chan struct{}, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Refuse any other token or path.
		if r.URL.Path != AdmitPath || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer good") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		// Hold the socket and report when the admission closes it.
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		<-conn.CloseRead(context.WithoutCancel(r.Context())).Done()
		closed <- struct{}{}
	}))
	defer server.Close()

	// Save sign-ins to a session file nothing has saved yet.
	path := filepath.Join(t.TempDir(), "modlock", "hyperline-session.json")
	save := func(token string, expires time.Duration) {
		// Write the session as modlock login saves it.
		t.Helper()
		data, err := (&publish.Session{Origin: server.URL, Token: token, Name: "creator", ExpiresAt: time.Now().Add(expires).UnixMilli()}).MarshalJSON()
		if err == nil {
			err = os.MkdirAll(filepath.Dir(path), 0o700)
		}
		if err == nil {
			err = os.WriteFile(path, data, 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}

	// Run the admission, and wait for each state it should reach.
	key, _, err := crypto.GenerateEd25519Key(nil)
	if err != nil {
		t.Fatal(err)
	}
	admission := NewAdmission(server.URL, key, SavedSignIn{Path: path, Origin: server.URL})
	go admission.Run(ctx)
	await := func(want AdmissionState) {
		t.Helper()
		for {
			changed := admission.Changed()
			if state, _, _ := admission.Snapshot(); state == want {
				return
			}
			select {
			case <-changed:
			case <-ctx.Done():
				state, _, failure := admission.Snapshot()
				t.Fatalf("waited for %v, still %v (%s)", want, state, failure)
			}
		}
	}
	await(AdmissionState_ADMISSION_STATE_SIGNED_OUT)
	if admission.Paused() == nil {
		t.Fatal("a signed-out admission is not paused")
	}

	// A sign-in saved after start admits at once.
	save("good", time.Hour)
	await(AdmissionState_ADMISSION_STATE_ADMITTED)
	if err := admission.Paused(); err != nil {
		t.Fatal("an admitted admission is paused:", err)
	}

	// Removing it closes the socket.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	await(AdmissionState_ADMISSION_STATE_SIGNED_OUT)
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("the removed sign-in's socket stayed open")
	}

	// A refused sign-in pauses until another is saved.
	save("stale", time.Hour)
	await(AdmissionState_ADMISSION_STATE_REFUSED)
	if admission.Paused() == nil {
		t.Fatal("a refused admission is not paused")
	}
	save("good", time.Hour)
	await(AdmissionState_ADMISSION_STATE_ADMITTED)

	// An expiring sign-in signs out at its expiry, with no change to the file.
	save("good-briefly", 1500*time.Millisecond)
	await(AdmissionState_ADMISSION_STATE_ADMITTED)
	await(AdmissionState_ADMISSION_STATE_SIGNED_OUT)
}

// TestAdmissionUseRetriesAtOnce starts a host, join or probe while the
// admission waits to reconnect, and checks that it is admitted at once rather
// than after the rest of the backoff.
func TestAdmissionUseRetriesAtOnce(t *testing.T) {
	// The service fails each attempt until it comes back.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var back atomic.Bool
	attempts := make(chan struct{}, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Fail while the service is down.
		attempts <- struct{}{}
		if !back.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}

		// Hold the socket until the admission closes it.
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		<-conn.CloseRead(context.WithoutCancel(r.Context())).Done()
	}))
	defer server.Close()

	// Fail twice, so the admission waits 2 s before its next attempt. A call
	// made while it still dials only rereads the sign-in, so wait for the
	// failure that starts the wait.
	key, _, err := crypto.GenerateEd25519Key(nil)
	if err != nil {
		t.Fatal(err)
	}
	admission := NewAdmission(server.URL, key, fixedSignIn{Token: "good", Account: "creator", Expires: time.Now().Add(time.Hour)})
	go admission.Run(ctx)
	for range 2 {
		select {
		case <-attempts:
		case <-ctx.Done():
			t.Fatal("the admission did not attempt")
		}
	}
	for {
		changed := admission.Changed()
		if _, _, failure := admission.Snapshot(); failure != "" {
			break
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("the second attempt did not fail")
		}
	}

	// Once the service is back, a call that needs a link is admitted well
	// within the backoff.
	back.Store(true)
	if err := admission.Use(); err != nil {
		t.Fatal(err)
	}
	waited, stop := context.WithTimeout(ctx, 750*time.Millisecond)
	defer stop()
	for {
		changed := admission.Changed()
		if state, _, _ := admission.Snapshot(); state == AdmissionState_ADMISSION_STATE_ADMITTED {
			return
		}
		select {
		case <-changed:
		case <-waited.Done():
			state, _, failure := admission.Snapshot()
			t.Fatalf("still %v (%s) after the call; it waited out the backoff", state, failure)
		}
	}
}

// unwatchedSignIn is a sign-in on a file system that reports no changes.
type unwatchedSignIn struct{ fixedSignIn }

// Watch fails.
func (unwatchedSignIn) Watch(context.Context, func()) error {
	return errors.New("no change events")
}

// TestAdmissionRereadsUnwatched reads a sign-in it cannot watch every few
// seconds, until its context ends.
func TestAdmissionRereadsUnwatched(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Expect three periodic wakes, then none after cancellation.
		ctx, cancel := context.WithCancel(t.Context())
		admission := NewAdmission("https://service.test", nil, unwatchedSignIn{})
		go admission.watch(ctx)
		start := time.Now()
		for i := range 3 {
			select {
			case <-admission.wake:
				if time.Since(start) != time.Duration(i+1)*rereadEvery {
					t.Errorf("reread %d came after %v", i, time.Since(start))
				}
			case <-ctx.Done():
				t.Fatalf("reread %d ended early", i)
			}
		}
		cancel()
		synctest.Wait()
		select {
		case <-admission.wake:
			t.Error("a wake followed the end")
		default:
		}
	})
}

// TestAdmissionAwaitSignIn returns once the saved sign-in is another, and
// reports when the wait ended first.
func TestAdmissionAwaitSignIn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Return right away when the sign-in already differs from the old token.
		admission := NewAdmission("https://service.test", nil, fixedSignIn{Token: "good"})
		if !admission.AwaitSignIn(t.Context(), "old") {
			t.Error("the new sign-in was not seen")
		}

		// A change of state alone keeps the wait.
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		go admission.set(AdmissionState_ADMISSION_STATE_REFUSED, SignIn{Token: "good"}, "")
		if admission.AwaitSignIn(ctx, "good") {
			t.Error("the same sign-in ended the wait")
		}
	})
}
