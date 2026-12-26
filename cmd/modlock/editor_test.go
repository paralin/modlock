package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"io"

	"github.com/paralin/modlock/project"
)

// useEditors gives the test an account whose only programs are the command
// lines of the editors named, outside any editor's terminal. Each command line
// records what it is asked to install, and fails for an extension whose name
// has "missing" in it. It returns the file they record to.
func useEditors(t *testing.T, commands ...string) string {
	// Leave the person's own editors and terminal out.
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in editors are shell scripts")
	}
	keepConfig(t)
	for _, name := range []string{"TERM_PROGRAM", "VSCODE_GIT_ASKPASS_NODE", "VSCODE_GIT_ASKPASS_MAIN"} {
		t.Setenv(name, "")
	}
	programs := t.TempDir()
	t.Setenv("PATH", programs)

	// Write the command lines.
	record := filepath.Join(t.TempDir(), "installed")
	t.Setenv("RECORD", record)
	for _, command := range commands {
		writeEditor(t, filepath.Join(programs, command))
	}
	return record
}

// writeEditor writes a stand-in editor command line to path.
func writeEditor(t *testing.T, path string) {
	t.Helper()
	writeTestFile(t, path, `#!/bin/sh
case "$*" in
*missing*) echo "Looking."; echo "No such extension."; exit 1 ;;
esac
echo "${0##*/} $*" >> "$RECORD"
`)
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestChooseEditors takes the editor a person names, or else every one
// installed, VS Code first.
func TestChooseEditors(t *testing.T) {
	// Name one by its command line or its name.
	useEditors(t, "codium", "code")
	for name, want := range map[string]string{
		"": "code codium", "CODE": "code", "vs code": "code", "VSCodium": "codium", "codium": "codium",
	} {
		chosen, err := chooseEditors(name)
		var got []string
		for _, e := range chosen {
			got = append(got, e.command)
		}
		if err != nil || strings.Join(got, " ") != want {
			t.Errorf("%q chose %q, %v, want %q", name, got, err, want)
		}
	}

	// Refuse one that is unknown or not installed.
	if _, err := chooseEditors("emacs"); err == nil || !strings.Contains(err.Error(), `does not know the editor "emacs"`) {
		t.Errorf("an unknown editor returned %v", err)
	}
	if _, err := chooseEditors("cursor"); err == nil || !strings.Contains(err.Error(), "cannot find Cursor's command line") {
		t.Errorf("a missing editor returned %v", err)
	}
	if e := preferredEditor(); e == nil || e.command != "code" {
		t.Errorf("modlock new offers %v, want VS Code", e)
	}

	// Say where to get the extension when there is no editor at all.
	t.Setenv("PATH", t.TempDir())
	if _, err := chooseEditors(""); err == nil || !strings.Contains(err.Error(), marketplace) {
		t.Errorf("no editor returned %v", err)
	}
	if e := preferredEditor(); e != nil {
		t.Errorf("modlock new offers %v without an editor", e)
	}
}

// TestTerminalEditor names the editor whose terminal this is from the paths
// its Git integration sets, and finds a command line that is not on PATH in
// the editor's own install.
func TestTerminalEditor(t *testing.T) {
	// Tell the forks from VS Code.
	useEditors(t, "code", "cursor", "codium")
	for paths, want := range map[string]string{
		"":                                 "code",
		"/usr/share/code/helper":           "code",
		"/opt/Cursor/resources/app/helper": "cursor",
		"/opt/vscodium/helper":             "codium",
		"/opt/zed/helper":                  "",
		"/opt/windsurf/helper":             "",
	} {
		t.Setenv("VSCODE_GIT_ASKPASS_NODE", paths)
		t.Setenv("TERM_PROGRAM", "vscode")
		if e, ok := terminalEditor(); ok != (want != "") || e.command != want {
			t.Errorf("a terminal of %q is %q, want %q", paths, e.command, want)
		}
		t.Setenv("TERM_PROGRAM", "xterm")
		if e, ok := terminalEditor(); ok {
			t.Errorf("another terminal is %q", e.command)
		}
	}

	// Find the command line inside an install, on a Mac and elsewhere.
	t.Setenv("PATH", t.TempDir())
	for _, install := range [][2]string{{"app", "app/bin/code"}, {"resources/app", "bin/cursor"}} {
		root := t.TempDir()
		program := filepath.Join(root, filepath.FromSlash(install[1]))
		writeEditor(t, program)
		askpass := filepath.Join(root, filepath.FromSlash(install[0]), "extensions", "git", "dist", "askpass-main.js")
		if got := bundledProgram(askpass, "cursor"); got != program {
			t.Errorf("the install's command line is %q, want %q", got, program)
		}
	}
	if got := bundledProgram("", "cursor"); got != "" {
		t.Errorf("no install has the command line %q", got)
	}
}

// TestEditorCommand installs the Modlock extension and that of the project's
// language into the editor asked for, and leaves both once they are there.
func TestEditorCommand(t *testing.T) {
	// Set the editor up in a Python project.
	record := useEditors(t, "cursor")
	t.Chdir(t.TempDir())
	writeTestFile(t, project.ManifestFile, `{"slug":"demo","version":"0.1.0","language":"LANGUAGE_PYTHON"}`)
	text := printed(t, "editor", "--editor", "cursor")
	for _, want := range []string{
		"installed the Modlock extension into Cursor from its extension store",
		"installed the Python extension, ms-python.python, into Cursor",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the first run lacks %q:\n%s", want, text)
		}
	}
	const want = "cursor --install-extension modlock.modlock\ncursor --install-extension ms-python.python\n"
	if data, err := os.ReadFile(record); err != nil || string(data) != want {
		t.Errorf("Cursor was asked for %q, %v, want %q", data, err, want)
	}

	// Run it again with both installed.
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{project.Extension, "ms-python.python"} {
		writeTestFile(t, filepath.Join(home, ".cursor", "extensions", id+"-1.0.0", "package.json"), "{}")
	}
	text = printed(t, "editor")
	if strings.Count(text, "is already in Cursor") != 2 {
		t.Errorf("the second run printed:\n%s", text)
	}
	if data, err := os.ReadFile(record); err != nil || string(data) != want {
		t.Errorf("the second run asked for %q, %v", data, err)
	}
}

// TestEditorInstallFailures names what the editor said, warning about a
// language's extension and failing for Modlock's with where to get it by hand.
func TestEditorInstallFailures(t *testing.T) {
	// The editor's last line explains the failure.
	useEditors(t, "code")
	found, err := chooseEditors("code")
	if err != nil {
		t.Fatal(err)
	}
	code := found[0]
	if err := code.install(t.Context(), "missing.extension"); err == nil || err.Error() != "No such extension" {
		t.Errorf("a failed install returned %v", err)
	}
	out := &printer{stdout: io.Discard, stderr: io.Discard, brief: true}
	addLanguage(t.Context(), out, code, "missing.extension", "Python")

	// Neither the store nor the release's file can be reached.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err = setUpEditor(ctx, out, code)
	if err == nil || !strings.Contains(err.Error(), extensionFile()) || !strings.Contains(err.Error(), marketplace) {
		t.Errorf("an editor out of reach returned %v", err)
	}
}

// TestExtensionFile takes the extension from this release, or from the newest
// one for a build that is none.
func TestExtensionFile(t *testing.T) {
	for version, want := range map[string]string{
		"dev":    "https://github.com/paralin/modlock/releases/latest/download/modlock.vsix",
		"v0.1.0": "https://github.com/paralin/modlock/releases/download/v0.1.0/modlock.vsix",
	} {
		useVersion(t, version)
		if got := extensionFile(); got != want {
			t.Errorf("%s takes %s, want %s", version, got, want)
		}
	}
}

// TestOfferExtensionOnce asks nobody when no person is at a terminal, and
// keeps the offer for later.
func TestOfferExtensionOnce(t *testing.T) {
	useEditors(t, "code")
	t.Setenv("TERM_PROGRAM", "vscode")
	if err := offerExtensionOnce(t.Context(), &printer{stdout: io.Discard, stderr: io.Discard, json: true}); err != nil {
		t.Fatal(err)
	}
	if config, _, err := readConfig(); err != nil || config.GetEditorOffered() {
		t.Errorf("the settings hold %v, %v", config, err)
	}
}
