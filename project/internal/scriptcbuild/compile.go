// Package scriptcbuild compiles a script mod to WebAssembly with scriptc.
//
// scriptc compiles a mirror of the program's sources outside any
// node_modules, with each TSX file's JSX lowered to calls and each JSON
// import given its type attribute: scriptc compiles no JSX, it runs a JSON
// import without the attribute as Node does, by throwing when the mod
// starts, and it judges a bare import as an npm package whenever a
// node_modules beside the source holds its declarations, even when the
// configuration maps it to source.
package scriptcbuild

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/paralin/modlock/project/internal/scriptc"
	"github.com/paralin/modlock/project/internal/scriptc/binaryen"
	"github.com/pkg/errors"
)

// module is the file scriptc writes in the entry's directory.
const module = "mod.wasm"

// attempts is how often the compiler runs on a program that crashes it.
const attempts = 3

// Source is the script mod to compile.
type Source struct {
	// Dir is the mod's directory.
	Dir string
	// Entry is the path of the mod's main module in Dir.
	Entry string
	// Library is the directory of the built modlock library.
	Library string
	// Tsgo is the type checker, which lists the program's files.
	Tsgo string
}

// Compile compiles source into a module fitted to the mod boundary, and returns
// it with the names of its functions, as JSON by index, or nil when it has
// none. The compiler's diagnostics go to output; they list what keeps a mod
// from compiling.
func Compile(ctx context.Context, source Source, output io.Writer) (compiled, symbols []byte, err error) {
	// Install the compiler.
	compiler, runtimePack, err := scriptc.Compiler(ctx)
	if err != nil {
		return nil, nil, err
	}

	// Make the mirror's directory, named as scriptc resolves it.
	mirror, err := os.MkdirTemp("", "modlock-scriptc-")
	if err != nil {
		return nil, nil, errors.Wrap(err, "mirror the mod's sources")
	}
	defer os.RemoveAll(mirror)
	if mirror, err = filepath.EvalSymlinks(mirror); err != nil {
		return nil, nil, errors.Wrap(err, "mirror the mod's sources")
	}

	// Mirror the program's sources, and write the entry beside the mirrored
	// project.
	project, names, err := source.mirrorSources(ctx, mirror, output)
	if err != nil {
		return nil, nil, err
	}
	own, err := source.projectPaths(ctx, project)
	if err != nil {
		return nil, nil, err
	}
	dir := filepath.Join(project, entryDir)
	if err := source.writeEntry(dir, own); err != nil {
		return nil, nil, err
	}

	// Compile the entry and fit the module to the mod boundary.
	built, err := build(ctx, compiler, runtimePack, dir, names, output)
	if err != nil {
		return nil, nil, err
	}
	fitted, err := scriptc.Fit(built)
	if err != nil {
		return nil, nil, err
	}
	compiled, symbols = finish(ctx, fitted, output)
	return compiled, symbols, nil
}

// build compiles the entry in dir into a WASI reactor and returns it. It prints
// what keeps the mod from compiling to output, naming the sources with names.
func build(ctx context.Context, compiler, runtimePack, dir string, names *strings.Replacer, output io.Writer) ([]byte, error) {
	// scriptc's cycle collector now and then crashes the compiler on a program
	// the next run compiles, so a run that a signal ends is tried again.
	var diagnostics bytes.Buffer
	var err error
	for attempt := 1; ; attempt++ {
		diagnostics.Reset()
		// The fit does not decode SIMD instructions, which scriptc writes into
		// a WASI module unless told not to.
		run := scriptc.Command(ctx, compiler, "build", "--lib", "--no-wasm-simd", "--profile", "profile.json", "-o", module)
		run.Dir = dir
		run.Env = append(os.Environ(), "SCRIPTC_TARGET=wasm32-wasi", "SCRIPTC_RUNTIME_PACK="+runtimePack)
		run.Stderr = &diagnostics
		err = run.Run()
		if attempt == attempts || !crashed(ctx, err) {
			break
		}
		_, _ = fmt.Fprintf(output, "scriptc crashed (%v); compiling again\n", err)
	}

	// Print the diagnostics, and name the first error in the returned one.
	named := names.Replace(diagnostics.String())
	_, _ = io.WriteString(output, named)
	if err != nil {
		if first := firstError(named); first != "" {
			return nil, errors.Errorf("scriptc cannot compile the mod: %s", first)
		}
		return nil, errors.Wrap(err, "scriptc cannot compile the mod")
	}
	built, err := os.ReadFile(filepath.Join(dir, module))
	return built, errors.Wrap(err, "read the scriptc build")
}

// finish optimizes the fitted module and moves its function names out of it
// into the symbols. It keeps a module it cannot optimize or strip as it is.
func finish(ctx context.Context, fitted []byte, output io.Writer) (compiled, symbols []byte) {
	// Optimize it.
	compiled = fitted
	optimized, err := binaryen.Optimize(ctx, fitted)
	if err != nil {
		_, _ = fmt.Fprintf(output, "%v; the module is not optimized\n", err)
	} else {
		compiled = optimized
	}

	// Take its names, which a shipped module does not carry.
	names, stripped, err := scriptc.ExtractNames(compiled)
	if err != nil {
		return compiled, nil
	}
	if len(names) > 0 {
		symbols, _ = json.Marshal(names)
	}
	return stripped, symbols
}

// firstError returns the first error line of scriptc's diagnostics,
// such as "main.ts:3:54 - error SC2020: ...", or "" when they hold none.
func firstError(diagnostics string) string {
	for line := range strings.Lines(diagnostics) {
		if strings.Contains(line, " - error ") {
			return strings.TrimSpace(line)
		}
	}
	return ""
}

// crashed reports whether err is a run of a program that a signal ended while
// ctx was live; canceling ctx kills the program with a signal too.
func crashed(ctx context.Context, err error) bool {
	var exit *exec.ExitError
	return ctx.Err() == nil && errors.As(err, &exit) && exit.ExitCode() == -1
}
