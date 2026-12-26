package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// keepConfig gives the test a configuration directory of its own.
func keepConfig(t *testing.T) {
	config := t.TempDir()
	t.Setenv("HOME", config)
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("AppData", config)
}

// writeTestFile writes data to path, making its directory.
func writeTestFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// modlock runs the command line with args as main does, and returns what it
// printed on standard output.
func modlock(t *testing.T, args ...string) (string, error) {
	// Capture standard output while running the CLI command.
	t.Helper()
	t.Setenv("MODLOCK_NO_UPDATE_CHECK", "1")
	var buf bytes.Buffer
	oldOut := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(&buf, r)
		close(done)
	}()

	// Run the command and restore standard output.
	out := &printer{stdout: w, stderr: io.Discard, current: Version}
	app := newApp(out)
	ctx, words := cutStartArgs(t.Context(), app.Commands, flagsFirst(app.Commands, append([]string{"modlock"}, args...)))
	failed := app.RunContext(ctx, words)
	_ = w.Close()
	os.Stdout = oldOut
	<-done
	_ = r.Close()
	return buf.String(), failed
}

// printed runs a command that must work and returns what it printed.
func printed(t *testing.T, args ...string) string {
	t.Helper()
	text, err := modlock(t, args...)
	if err != nil {
		t.Fatalf("modlock %v: %v", args, err)
	}
	return text
}

// refused checks that a command fails and says want.
func refused(t *testing.T, want string, args ...string) {
	t.Helper()
	if _, err := modlock(t, args...); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("modlock %v returned %v, want %q", args, err, want)
	}
}

// TestHelpListsEveryCommand gives each command one name and one line of help,
// and files the tools apart from what a new mod author starts with.
func TestHelpListsEveryCommand(t *testing.T) {
	// No two commands answer to the same name.
	var names []string
	all := commands(&printer{})
	for _, command := range all {
		names = append(names, command.Names()...)
		if command.Usage == "" {
			t.Errorf("%s says nothing in the help", command.Name)
		}
	}
	slices.Sort(names)
	if got := slices.Compact(slices.Clone(names)); len(got) != len(names) {
		t.Errorf("a name is used twice in %q", names)
	}

	// The help lists each one, the tools under their heading.
	help := printed(t, "help")
	first, tools, ok := strings.Cut(help, "tools:\n")
	if !ok {
		t.Fatalf("the help has no tools:\n%s", help)
	}
	for _, command := range all {
		in, heading := first, "the first commands"
		if command.Category != "" {
			in, heading = tools, "the tools"
		}
		if !strings.Contains(in, command.Usage) {
			t.Errorf("%s is not among %s", command.Name, heading)
		}
	}
}

// TestVersionCommand prints the version as --version does.
func TestVersionCommand(t *testing.T) {
	keepConfig(t)
	if text := printed(t, "version"); !strings.Contains(text, Version) || text != printed(t, "--version") {
		t.Errorf("version printed %q", text)
	}
}
