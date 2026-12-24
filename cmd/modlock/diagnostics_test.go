package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/paralin/modlock/publish"
)

// heldLogs is a service that holds the same log lines at every request.
type heldLogs struct {
	reports
	entries []*publish.LogEntry
}

// Logs returns the lines.
func (h heldLogs) Logs(context.Context, string, string, string) (*publish.LogsResponse, error) {
	return &publish.LogsResponse{Entries: h.entries}, nil
}

// TestFollowLogsPrintsADocumentPerLine follows a mod's log as a program: each
// line is a JSON document of its own, two lines of one moment both print, and
// ending the command is not an error.
func TestFollowLogsPrintsADocumentPerLine(t *testing.T) {
	// Follow until the lines are read.
	ctx, cancel := context.WithCancel(t.Context())
	reader, writer := io.Pipe()
	out := &printer{stdout: writer, json: true}
	held := heldLogs{entries: []*publish.LogEntry{{AtUnixMillis: 5, Line: "one"}, {AtUnixMillis: 5, Line: "two"}}}
	ended := make(chan error, 1)
	go func() {
		ended <- followLogs(ctx, out, held, "demo", "", "")
		_ = writer.Close()
	}()

	// Read each document.
	decoder := json.NewDecoder(reader)
	for _, want := range []string{"one", "two"} {
		var entry struct{ Line string }
		if err := decoder.Decode(&entry); err != nil || entry.Line != want {
			t.Fatalf("read %q, %v, want %q", entry.Line, err, want)
		}
	}

	// End it, with nothing more printed.
	cancel()
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		t.Errorf("after the lines: %v, want the end", err)
	}
	if err := <-ended; err != nil {
		t.Error(err)
	}
}
