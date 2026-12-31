package project

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/paralin/modlock/internal/runtimes"
	"github.com/paralin/modlock/sandbox"
	"github.com/pkg/errors"
)

// twinFrames is how many frames, five seconds of the frame clock, the twin
// check runs after a mod starts.
const twinFrames = 300

// defaultMap is the world a mod that names no map starts in.
const defaultMap = "dl_midtown"

// checkTwin runs the mod's WebAssembly module and its QuickJS bundle in lockstep
// in the sandbox, through Start, its player, its world and twinFrames frames,
// prints how many events both builds handled the same, and returns why the
// module cannot ship: the first event on which it behaves differently from the
// bundle, or why the check could not run. The bundle is the reference, since
// QuickJS runs JavaScript as written.
func (p *Project) checkTwin(ctx context.Context, output io.Writer, module, bundle []byte) error {
	events, err := p.playTwin(ctx, bundle, sandbox.TwinBuild{Module: module})
	var divergence *sandbox.Divergence
	if errors.As(err, &divergence) {
		return errors.Errorf("its WebAssembly build differs from QuickJS at event %d (%s): QuickJS %s, WebAssembly %s",
			divergence.Event, divergence.Method, divergence.Reference, divergence.Candidate)
	}
	if err != nil {
		return errors.Wrap(err, "the check against QuickJS cannot run")
	}
	_, _ = fmt.Fprintf(output, "The WebAssembly build behaves as the QuickJS bundle does over %d events.\n", events)
	return nil
}

// checkBundle plays the release bundle and written, the dev build's bundle, in
// lockstep as checkTwin does, and returns an error that names what the release
// leaves out: an event it never asks for, a call it does not make, or a failure
// of its own. Players would run a mod with those parts missing. A difference
// that loses nothing only gets a warning, since minifying changes the names a
// mod can send, and so does a check that found no QuickJS runtime.
func (p *Project) checkBundle(ctx context.Context, output io.Writer, written, bundled []byte) error {
	// Play both.
	_, err := p.playTwin(ctx, written, sandbox.TwinBuild{Source: bundled})
	var divergence *sandbox.Divergence
	if !errors.As(err, &divergence) {
		if err != nil {
			_, _ = fmt.Fprintf(output, "warning: nothing checked that the release bundle behaves as the mod does: %v\n", err)
		}
		return nil
	}
	parted := fmt.Sprintf("At event %d (%s) your mod %s, but the release bundle %s.",
		divergence.Event, divergence.Method, divergence.Reference, divergence.Candidate)
	if !divergence.Loses() {
		_, _ = fmt.Fprintf(output, "warning: the release bundle does not send all that your mod sends. %s"+
			" It leaves nothing out, so it was built. A release has other function and class names, so check whether your mod sends one.\n", parted)
		return nil
	}

	// Name what the release leaves out, and what to do about it.
	if names := divergence.Unheard; len(names) != 0 {
		parted += fmt.Sprintf("\nIt never asks for these events, so your handlers for them would not run: %s.", strings.Join(names, ", "))
	}
	if names := divergence.Uncalled; len(names) != 0 {
		parted += fmt.Sprintf("\nIt leaves out calls to %s.", strings.Join(names, ", "))
	}
	return errors.Errorf("the release bundle does less than your mod does, so the build stopped.\n%s\n"+
		"Your code is probably fine. Please report this message at https://github.com/paralin/modlock/issues. You can still play the mod with modlock play.", parted)
}

// playTwin plays the QuickJS script reference and the candidate in lockstep
// in the sandbox, through Start, a player, the mod's world and twinFrames
// frames, and returns how many events both handled the same. A candidate
// without a module is a script for QuickJS too. The error is a
// *sandbox.Divergence when the two part, and otherwise says why they could not
// be played.
func (p *Project) playTwin(ctx context.Context, reference []byte, candidate sandbox.TwinBuild) (int, error) {
	// Read the QuickJS runtime and keep compiled modules where play does, so
	// an unchanged runtime compiles once.
	interpreter, err := p.quickJS(ctx)
	if err != nil {
		return 0, err
	}
	if candidate.Module == nil {
		candidate.Module = interpreter
	}
	compiled := ""
	if dir, err := os.UserCacheDir(); err == nil {
		compiled = filepath.Join(dir, "modlock", "compiled")
	}
	cache := sandbox.CompilationCache(compiled)
	defer cache.Close(ctx)

	// Play both the same session.
	twin, err := sandbox.NewTwin(ctx, sandbox.TwinBuild{Module: interpreter, Source: reference}, candidate, nil, cache)
	if err != nil {
		return 0, err
	}
	defer twin.Close(ctx)
	world := p.Manifest.GetMap()
	if world == "" {
		world = defaultMap
	}
	err = twin.Play(ctx, world, twinFrames)
	return twin.Events(), err
}

// quickJS returns the QuickJS runtime's module: one built with zig, or the
// host's own where that cannot be built.
func (p *Project) quickJS(ctx context.Context) ([]byte, error) {
	path, err := runtimes.QuickJS(ctx)
	if err != nil && p.Interpreters != nil {
		var dir string
		if dir, err = p.Interpreters(ctx); err == nil {
			path = filepath.Join(dir, "quickjs.wasm")
		}
	}
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}
