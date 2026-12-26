package session

import (
	"errors"
	"strings"
	"testing"
)

// TestConsoleFilter drops the server's per-frame console noise and keeps every
// other line whole, however the host wrote it.
func TestConsoleFilter(t *testing.T) {
	var kept strings.Builder
	filter := &consoleFilter{out: &kept}
	for _, part := range []string{"ready\nCTextConsole", "Win::GetLine: 6\nmap ", "loaded\n", "unfinished"} {
		if n, err := filter.Write([]byte(part)); n != len(part) || err != nil {
			t.Fatalf("wrote %d of %d bytes: %v", n, len(part), err)
		}
	}
	if want := "ready\nmap loaded\n"; kept.String() != want {
		t.Fatalf("kept %q, want %q", kept.String(), want)
	}
}

// brokenWriter fails every write.
type brokenWriter struct{}

// errBroken is what a brokenWriter fails with.
var errBroken = errors.New("the log is full")

// Write fails.
func (brokenWriter) Write([]byte) (int, error) { return 0, errBroken }

// TestConsoleFilterFails passes on the failure of what takes the lines.
func TestConsoleFilterFails(t *testing.T) {
	filter := &consoleFilter{out: brokenWriter{}}
	if _, err := filter.Write([]byte("ready\n")); !errors.Is(err, errBroken) {
		t.Fatalf("failed with %v, want %v", err, errBroken)
	}
}
