package project

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/paralin/modlock/internal/toolchain"
	"github.com/paralin/modlock/sandbox"
	"github.com/pkg/errors"
	"github.com/tetratelabs/wazero"
)

// twinFrames is how many frames, five seconds of the frame clock, the twin
// check runs after a mod starts.
const twinFrames = 300

// defaultMap is the world a mod that names no map starts in.
const defaultMap = "dl_midtown"

// checkTwin runs the mod's scriptc module and its QuickJS bundle in lockstep
// in the sandbox, through Start, its player, its world and twinFrames frames,
// prints how many events both builds handled the same, and returns why the
// module cannot ship: the first event on which it behaves differently from the
// bundle, or why the check could not run. The bundle is the reference, since
// QuickJS runs JavaScript as written.
func (p *Project) checkTwin(ctx context.Context, output io.Writer, module, bundle []byte) error {
	err := p.playTwin(ctx, output, module, bundle)
	var divergence *sandbox.Divergence
	if errors.As(err, &divergence) {
		return errors.Errorf("its WebAssembly build differs from QuickJS at event %d (%s): QuickJS %s, WebAssembly %s",
			divergence.Event, divergence.Method, divergence.Reference, divergence.Candidate)
	}
	return errors.Wrap(err, "the check against QuickJS cannot run")
}

// playTwin plays both builds the same session and prints how many events they
// handled the same.
func (p *Project) playTwin(ctx context.Context, output io.Writer, module, bundle []byte) error {
	// Build the QuickJS runtime and keep compiled modules where play does, so
	// an unchanged runtime compiles once.
	interpreter, err := toolchain.QuickJS(ctx)
	if err != nil {
		return err
	}
	reference, err := os.ReadFile(interpreter)
	if err != nil {
		return err
	}
	var cache wazero.CompilationCache
	if dir, err := os.UserCacheDir(); err == nil {
		if cache, err = wazero.NewCompilationCacheWithDir(filepath.Join(dir, "modlock", "compiled")); err == nil {
			defer cache.Close(ctx)
		}
	}

	// Play both builds.
	twin, err := sandbox.NewTwin(ctx, reference, module, nil, cache)
	if err != nil {
		return err
	}
	defer twin.Close(ctx)
	if err := twin.Play(ctx, bundle, cmp.Or(p.Manifest.GetMap(), defaultMap), twinFrames); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(output, "The WebAssembly build behaves as the QuickJS bundle does over %d events.\n", twin.Events())
	return nil
}
