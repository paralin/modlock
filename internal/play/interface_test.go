package play

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

// TestListenMovesOffATakenPort serves on another port when a program holds
// the one asked for, and stops serving when its context ends.
func TestListenMovesOffATakenPort(t *testing.T) {
	// Ask twice for one port.
	first, err := Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	taken := first.Addr().(*net.TCPAddr).Port
	second, err := Listen(taken)
	if err != nil {
		t.Fatal(err)
	}
	if second.Addr().(*net.TCPAddr).Port == taken {
		t.Fatal("two listeners share a port")
	}

	// Serve on the second until the context ends.
	ctx, cancel := context.WithCancel(t.Context())
	srv := &http.Server{Handler: http.NotFoundHandler(), ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() {
		defer context.AfterFunc(ctx, func() { _ = srv.Close() })()
		if err := srv.Serve(second); err != http.ErrServerClosed {
			served <- err
			return
		}
		served <- nil
	}()
	response, err := http.Get("http://" + second.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	cancel()
	if err := <-served; err != nil {
		t.Errorf("a stopped server returned %v", err)
	}
}
