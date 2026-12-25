package mcp

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/pkg/errors"
)

// brokenPipe takes nothing, as the output of a client that left does.
type brokenPipe struct{}

// Write fails.
func (brokenPipe) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

// TestStdioLongMessage ends the session on a line past the limit, since what
// follows cannot be told apart from it.
func TestStdioLongMessage(t *testing.T) {
	server, _ := newTestServer()
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"` + strings.Repeat("a", maxMessage) + `"}` + "\n")
	var out bytes.Buffer
	if err := server.ServeStdio(t.Context(), in, &out); err == nil || !strings.Contains(err.Error(), "read the client's messages") {
		t.Errorf("got %v, want the message refused", err)
	}
	if out.Len() != 0 {
		t.Errorf("answered %s", out.String())
	}
}

// TestStdioClientGone cancels the calls in progress once nobody reads the
// answers, though the client's messages stay open.
func TestStdioClientGone(t *testing.T) {
	server, canceled := newTestServer()
	in, client := io.Pipe()
	defer client.Close()
	ended := make(chan error, 1)
	go func() { ended <- server.ServeStdio(t.Context(), in, brokenPipe{}) }()
	for _, message := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"wait"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
	} {
		if _, err := io.WriteString(client, message+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	<-canceled
	if err := <-ended; err != nil {
		t.Errorf("ended with %v", err)
	}
}

// TestStdioBlankAndRepeated skips a blank line, and refuses a request whose ID
// names one still running.
func TestStdioBlankAndRepeated(t *testing.T) {
	// Leave a call running.
	server, canceled := newTestServer()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	in, client := io.Pipe()
	defer client.Close()
	answers, out := io.Pipe()
	ended := make(chan error, 1)
	go func() { ended <- server.ServeStdio(ctx, in, out) }()
	wait := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"wait"}}`
	go func() { _, _ = io.WriteString(client, wait+"\n\n"+wait+"\n") }()

	// The only answer refuses the second.
	answer := make([]byte, 4096)
	n, err := answers.Read(answer)
	if err != nil || !strings.Contains(string(answer[:n]), `"id":7,"error":{"code":-32600`) || !strings.Contains(string(answer[:n]), "still running") {
		t.Errorf("answered %s, %v", answer[:n], err)
	}

	// Ending the session ends the call.
	cancel()
	<-canceled
	if err := <-ended; err != nil {
		t.Errorf("ended with %v", err)
	}
}
