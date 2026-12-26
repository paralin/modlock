package project

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paralin/modlock/js"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// TestCheckBundle checks that a release bundle that behaves as the mod does
// passes, though its errors print other stacks, that one which sends a function's
// name passes with a warning, and that one which lost a handler or a call is
// refused with what it lost, even after a difference that loses nothing.
func TestCheckBundle(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads Node and Rolldown and builds the QuickJS runtime")
	}
	if _, err := exec.LookPath("zig"); err != nil {
		t.Skip("zig is not on PATH")
	}
	ctx := context.Background()
	library, err := js.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(ctx, filepath.Join(t.TempDir(), "probe"), "", wasm.Manifest_LANGUAGE_TYPESCRIPT, "", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	write := func(t *testing.T, name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(p.Dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// check bundles mod as the dev build does and release as a release does,
	// and returns the check's error and warnings.
	check := func(t *testing.T, mod, release string) (string, string) {
		t.Helper()
		write(t, p.scriptEntry(), mod)
		written, _, err := p.bundle(ctx, library, p.scriptEntry(), io.Discard, Dev)
		if err != nil {
			t.Fatal(err)
		}
		write(t, p.scriptEntry(), release)
		bundled, _, err := p.bundle(ctx, library, p.scriptEntry(), io.Discard, Release)
		if err != nil {
			t.Fatal(err)
		}
		var output bytes.Buffer
		if err := p.checkBundle(ctx, &output, written, bundled); err != nil {
			return err.Error(), output.String()
		}
		return "", output.String()
	}

	const (
		imports  = "import { log, onChat, onDamage, onFrame, onStart, serverCommand } from 'modlock'\n"
		settings = "onStart(() => { serverCommand('sv_cheats 0') })\n"
		handlers = "onDamage(() => {})\nonChat((line) => log(line.text))\n"
		fault    = "onFrame(() => { throw new Error('a line with a stack') })\n"
		named    = "function greeting() { serverCommand(`say ${greeting.name}`) }\nonStart(greeting)\n"
		later    = "let frames = 0\nonFrame(() => { if (++frames === 9) serverCommand('sv_cheats 1') })\n"
		mod      = imports + settings + handlers + fault
	)
	for name, c := range map[string]struct {
		// mod and release are what the dev build and the release bundle.
		mod, release string
		// refused and warned are what the error and the warning say, or empty
		// for none.
		refused, warned []string
	}{
		"healthy":       {mod, mod, nil, nil},
		"function name": {mod + named, mod + named, nil, []string{"event 1 (Start)", "say greeting", "leaves nothing out"}},
		"lost handlers": {mod, imports + settings + fault, []string{"event 1 (Start)", "would not run: damage, chat."}, nil},
		"lost call":     {mod, imports + handlers + fault, []string{`ServerCommand "sv_cheats 0"`, "leaves out calls to ServerCommand."}, nil},
		"lost later":    {imports + named + later, imports + named + "onFrame(() => {})\n", []string{"event 13 (Frame)", `"sv_cheats 1"`}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			refused, warned := check(t, c.mod, c.release)
			for _, got := range []struct {
				kind, text string
				want       []string
			}{{"error", refused, c.refused}, {"warning", warned, c.warned}} {
				if (got.text != "") != (len(got.want) != 0) {
					t.Errorf("the %s is %q, want it to name %q", got.kind, got.text, got.want)
				}
				for _, want := range got.want {
					if !strings.Contains(got.text, want) {
						t.Errorf("the %s does not name %q:\n%s", got.kind, want, got.text)
					}
				}
			}
		})
	}

	// Without an interpreter the build goes on and says nothing was checked.
	t.Run("no interpreter", func(t *testing.T) {
		t.Setenv("PATH", "")
		t.Setenv("XDG_CACHE_HOME", t.TempDir())
		p.Interpreters = func(context.Context) (string, error) { return "", errors.New("offline") }
		var output bytes.Buffer
		if err := p.checkBundle(ctx, &output, nil, nil); err != nil || !strings.Contains(output.String(), "offline") {
			t.Fatalf("without an interpreter: %v, %q", err, output.String())
		}
	})
}
