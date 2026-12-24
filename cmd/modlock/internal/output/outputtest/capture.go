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
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = writer
	path, fnErr := fn()
	os.Stdout = stdout
	_ = writer.Close()
	printed, _ := io.ReadAll(reader)
	if fnErr != nil {
		t.Fatal(fnErr)
	}
	return string(printed), path
}
