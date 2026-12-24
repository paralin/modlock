// Package outputtest keeps what a command prints, for tests.
package outputtest

import (
	"io"
	"os"
	"testing"
)

// Capture runs fn with standard output kept, returning what it printed and
// fn's path, and failing the test on fn's error.
func Capture(t *testing.T, fn func() (string, error)) (string, string) {
	// Put a pipe in the place of standard output.
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = writer

	// Run fn, then read what the pipe took.
	path, fnErr := fn()
	os.Stdout = stdout
	_ = writer.Close()
	printed, _ := io.ReadAll(reader)
	if fnErr != nil {
		t.Fatal(fnErr)
	}
	return string(printed), path
}
