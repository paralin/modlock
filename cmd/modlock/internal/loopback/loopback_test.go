package loopback

import (
	"context"
	"net"
	"net/http"
	"testing"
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
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, second, http.NotFoundHandler()) }()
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
