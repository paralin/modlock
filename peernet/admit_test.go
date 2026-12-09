package peernet

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aperturerobotics/go-websocket"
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
