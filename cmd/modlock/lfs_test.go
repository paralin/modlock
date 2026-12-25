package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestLFSSetup points a repository's git-lfs at this executable's agent.
func TestLFSSetup(t *testing.T) {
	// Make a repository, away from the person's own Git settings.
	for _, program := range []string{"git", "git-lfs"} {
		if _, err := exec.LookPath(program); err != nil {
			t.Skip("the test needs " + program)
		}
	}
	keepConfig(t)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Chdir(t.TempDir())
	if _, err := git(t.Context(), "init"); err != nil {
		t.Fatal(err)
	}

	// Set it up and read the settings back.
	if text := printed(t, "lfs", "setup"); !strings.Contains(text, "LFS files go to this PC's mod store") {
		t.Errorf("setup printed %q", text)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"lfs.standalonetransferagent":           "modlock",
		"lfs.customtransfer.modlock.path":       exe,
		"lfs.customtransfer.modlock.args":       "lfs agent",
		"lfs.customtransfer.modlock.concurrent": "false",
	} {
		if got, err := git(t.Context(), "config", "--local", name); err != nil || got != want {
			t.Errorf("%s is %q, %v, want %q", name, got, err, want)
		}
	}
}

// TestLFSNeedsARepository passes on what git says outside a repository, and
// the agent also tells git-lfs.
func TestLFSNeedsARepository(t *testing.T) {
	// Setup fails.
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("the test needs git")
	}
	keepConfig(t)
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", dir)
	t.Chdir(dir)
	refused(t, "install git-lfs in this repository: git lfs install", "lfs", "setup")

	// The agent answers git-lfs's first request with the reason.
	request, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer request.Close()
	if _, err := writer.WriteString(`{"event":"init","operation":"upload"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	stdin := os.Stdin
	os.Stdin = request
	defer func() { os.Stdin = stdin }()
	answer, err := modlock(t, "lfs", "agent")
	if err == nil || !strings.Contains(err.Error(), "not a git repository") || !strings.Contains(answer, "not a git repository") {
		t.Errorf("the agent answered %q and returned %v", answer, err)
	}
}
