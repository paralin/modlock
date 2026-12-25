package adoption

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aperturerobotics/go-websocket"
	"github.com/paralin/modlock/src/host_app/control"
)

// TestSendKeepsTheSocketWhenTheSessionEnds sends a result as the session ends.
// The store still receives it, and the socket stays open for a normal close.
func TestSendKeepsTheSocketWhenTheSessionEnds(t *testing.T) {
	// The store reads one result, then waits for the socket to close.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	received := make(chan string, 1)
	closed := make(chan websocket.StatusCode, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		if _, data, err := conn.Read(ctx); err == nil {
			result := &control.ServiceResult{}
			if err := result.UnmarshalVT(data); err != nil {
				t.Error(err)
			}
			received <- result.GetId()
			_, _, err = conn.Read(ctx)
			closed <- websocket.CloseStatus(err)
			return
		}
		closed <- -1
	}))
	defer server.Close()
	conn, _, err := websocket.Dial(ctx, server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	// Send with a session that has ended, then close.
	session, end := context.WithCancel(ctx)
	end()
	setups := &Application{}
	if err := setups.Send(session, conn, &control.ServiceResult{Id: "apply-1"}); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatal(err)
	}
	if status := <-closed; status != websocket.StatusNormalClosure {
		t.Fatal("the store saw the socket close with", status)
	}
	if id := <-received; id != "apply-1" {
		t.Fatal("the store received", id)
	}
}

// TestOffer restarts the mod for a configuration it does not run, once each
// time the store offers it.
func TestOffer(t *testing.T) {
	// Adopt the first configuration.
	first, second := &control.ServiceReply{Id: "apply-1"}, &control.ServiceReply{Id: "apply-2"}
	setups := &Application{}
	offer := func(next *control.ServiceReply, want bool) {
		t.Helper()
		if got := setups.Offer(next); got != want {
			t.Errorf("offering %v restarts the mod: %v, want %v", next, got, want)
		}
	}
	offer(nil, false)
	offer(first, true)
	offer(first.CloneVT(), false)
	setups.adopt(&control.ServiceResult{Id: "apply-1"})

	// A failed one leaves the first running, and may be offered again after it.
	offer(second, true)
	setups.adopt(&control.ServiceResult{Id: "apply-2", Error: "no such map"})
	offer(first, false)
	offer(second, true)

	// An adopted one takes the first one's place.
	setups.adopt(&control.ServiceResult{Id: "apply-2"})
	offer(first, true)
	offer(nil, false)
}

// TestReplayNothing writes nothing before the first result.
func TestReplayNothing(t *testing.T) {
	if err := (&Application{}).Replay(t.Context(), nil); err != nil {
		t.Error(err)
	}
}
