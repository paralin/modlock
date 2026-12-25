package main

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/internal/terminal/prompt"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/src/wasm"
)

// TestNewCreatesAProject writes a project in the language asked for and prints
// the next steps, asking nothing without a terminal.
func TestNewCreatesAProject(t *testing.T) {
	// Name the mod, or take its directory's name.
	keepConfig(t)
	t.Setenv("CI", "1")
	t.Chdir(t.TempDir())
	text := printed(t, "new", "zombie-tag", "--language", "Luau", "--name", "Zombies!")
	if !strings.HasPrefix(text, "created zombie-tag in ") || !strings.HasSuffix(text, "next: cd zombie-tag\nthen: "+invocation()+" dev\n") {
		t.Errorf("new printed %q", text)
	}
	text = printed(t, "new", "zombie-python", "--language", "python")
	if !strings.Contains(text, "open the zombie-python folder itself in your editor") {
		t.Errorf("a new Python project printed %q", text)
	}
	for dir, want := range map[string]*wasm.Manifest{
		"zombie-tag":    {Slug: "zombie-tag", Name: "Zombies!", Language: wasm.Manifest_LANGUAGE_LUAU},
		"zombie-python": {Slug: "zombie-python", Name: "Zombie Python", Language: wasm.Manifest_LANGUAGE_PYTHON},
	} {
		manifest, err := project.ReadManifest(dir)
		if err != nil {
			t.Fatal(err)
		}
		if manifest.GetSlug() != want.GetSlug() || manifest.GetName() != want.GetName() || manifest.GetLanguage() != want.GetLanguage() {
			t.Errorf("%s holds %v, want %v", dir, manifest, want)
		}
	}

	// Leave a directory with files alone.
	refused(t, "already has files in it", "new", "zombie-tag", "--language", "luau")
}

// TestNewRefusals names what it lacks and writes nothing.
func TestNewRefusals(t *testing.T) {
	keepConfig(t)
	t.Chdir(t.TempDir())
	refused(t, "give the new project's directory", "new")
	refused(t, "modlock new takes one directory", "new", "a", "b")
	refused(t, "modlock cannot create cobol mods yet", "new", "a", "--language", "cobol")
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
		t.Errorf("a refused project left %v, %v", entries, err)
	}
}

// TestNewLanguage takes the first language when nobody is there to ask.
func TestNewLanguage(t *testing.T) {
	for flag, want := range map[string]wasm.Manifest_Language{
		"": wasm.Manifest_LANGUAGE_TYPESCRIPT, " Go ": wasm.Manifest_LANGUAGE_GO, "javascript": wasm.Manifest_LANGUAGE_JAVASCRIPT,
	} {
		if got, err := newLanguage(nil, flag); err != nil || got.manifest != want {
			t.Errorf("%q chose %v, %v, want %v", flag, got.manifest, err, want)
		}
	}
}

// TestInvocation names modlock as the person can run it: from their PATH, or
// through npx when npm started this run.
func TestInvocation(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for agent, want := range map[string]string{"": "modlock", "npm/11": "npx @modlock/modlock"} {
		t.Setenv("npm_config_user_agent", agent)
		if got := invocation(); got != want {
			t.Errorf("started by %q, the person runs %q, want %q", agent, got, want)
		}
	}
}

// TestCancelled ends a cancelled question as an interrupt does, and passes on
// any other failure.
func TestCancelled(t *testing.T) {
	var exit cli.ExitCoder
	if err := cancelled(prompt.ErrCancelled); !errors.As(err, &exit) || exit.ExitCode() != 130 || err.Error() != "" {
		t.Errorf("a cancelled question returned %v", err)
	}
	other := errors.New("no network")
	if err := cancelled(other); err != other {
		t.Errorf("another failure became %v", err)
	}
	if err := cancelled(nil); err != nil {
		t.Errorf("success became %v", err)
	}
}
