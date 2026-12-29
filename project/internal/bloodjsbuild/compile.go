// Package bloodjsbuild compiles a bundled Modlock script to WebAssembly through
// BloodJS's generic AOT reactor backend (`bloodjs aot --wasm-cdylib`).
package bloodjsbuild

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/pkg/errors"
)

// Options configures a BloodJS AOT WebAssembly build.
type Options struct {
	// BloodJSRoot is the BloodJS workspace directory (defaults to BLOODJS_ROOT).
	BloodJSRoot string
	// BloodBin is the Blood compiler executable (defaults to BLOOD_BIN or "blood").
	BloodBin string
	// BloodJSBin is the bloodjs CLI executable (defaults to BLOODJS_BIN).
	BloodJSBin string
}

// Compile wraps bundle (a Modlock QuickJS bundle) with Modlock's host_call /
// host_read transport shim, runs `bloodjs aot --wasm-cdylib`, and compiles the
// emitted Blood package to a standalone wasm32-unknown-unknown cdylib importing
// `modlock.host_call`/`modlock.host_read` and exporting `memory`, `_initialize`,
// and `modlock_event`.
func Compile(ctx context.Context, bundle []byte, opts Options, output io.Writer) ([]byte, error) {
	// Resolve the BloodJS workspace and tool binaries from options or environment.
	root, bloodBin, bloodjsBin, err := resolveTools(opts)
	if err != nil {
		return nil, err
	}

	// Stage the generated Blood package inside BloodJS's examples/ member tree
	// so `blood build` reuses the cached `js` runtime package.
	pkgDir, err := os.MkdirTemp(filepath.Join(root, "examples"), "bloodjs-aot-")
	if err != nil {
		return nil, errors.Wrap(err, "create bloodjs aot staging directory")
	}
	defer os.RemoveAll(pkgDir)

	// Write the wrapped Modlock reactor entry for `bloodjs aot`.
	entryPath := filepath.Join(pkgDir, "entry.ts")
	if err := os.WriteFile(entryPath, wrapBundle(bundle), 0o644); err != nil {
		return nil, errors.Wrap(err, "write bloodjs aot entry")
	}

	// Lower the wrapped bundle into a Blood package with Modlock's WASM ABI.
	// Omit CLDR/IANA Intl tables automatically when the mod bundle never references Intl.
	pkgName := "aot_" + strings.ReplaceAll(filepath.Base(pkgDir), "-", "_")
	aotArgs := []string{
		"aot", entryPath,
		"-o", pkgDir,
		"--package", pkgName,
		"--wasm-cdylib",
		"--import-module", "modlock",
		"--export-prefix", "modlock_",
	}
	if !bytes.Contains(bundle, []byte("Intl")) {
		aotArgs = append(aotArgs, "--no-intl")
	}
	if err := runCommand(ctx, "", output, "bloodjs aot", bloodjsBin, aotArgs...); err != nil {
		return nil, err
	}

	// Compile the emitted Blood package to a standalone wasm32-unknown-unknown cdylib.
	outWasm := filepath.Join(pkgDir, "mod.wasm")
	if err := runCommand(ctx, root, output, "blood build wasm32", bloodBin,
		"build", pkgName,
		"--target", "wasm32-unknown-unknown",
		"--emit", "cdylib",
		"--release",
		"--opt", "s",
		"--lto", "thin",
		"-o", outWasm,
	); err != nil {
		return nil, err
	}

	// Read and return the compiled WebAssembly module.
	wasmBytes, err := os.ReadFile(outWasm)
	if err != nil {
		return nil, errors.Wrap(err, "read compiled wasm module")
	}
	return wasmBytes, nil
}

// resolveTools returns the BloodJS workspace path, Blood compiler binary, and
// bloodjs CLI binary from opts or environment defaults.
func resolveTools(opts Options) (root, bloodBin, bloodjsBin string, err error) {
	// Resolve the BloodJS workspace root.
	root = opts.BloodJSRoot
	if root == "" {
		root = os.Getenv("BLOODJS_ROOT")
	}
	if root == "" {
		return "", "", "", errors.New("BLOODJS_ROOT is not set")
	}

	// Resolve the Blood compiler and bloodjs CLI binaries.
	bloodBin = opts.BloodBin
	if bloodBin == "" {
		bloodBin = os.Getenv("BLOOD_BIN")
	}
	if bloodBin == "" {
		bloodBin = "blood"
	}
	bloodjsBin = opts.BloodJSBin
	if bloodjsBin == "" {
		bloodjsBin = os.Getenv("BLOODJS_BIN")
	}
	if bloodjsBin == "" {
		return "", "", "", errors.New("BLOODJS_BIN is not set")
	}
	return root, bloodBin, bloodjsBin, nil
}

const (
	reactorHeader = `declare function host_call(data: Uint8Array): number;
declare function host_read(data: Uint8Array): void;
globalThis.__modlock = {
  hostCall(data) {
    const reply = new Uint8Array(host_call(data));
    host_read(reply);
    return reply;
  }
};
`
	reactorFooter = `
export function event(size: number): Uint8Array {
  const req = new Uint8Array(size);
  host_read(req);
  return globalThis.__modlock.event(req);
}
`
)

// wrapBundle wraps a Modlock QuickJS bundle with Modlock's __modlock transport
// shim over ambient host_call/host_read imports and exports event(size).
func wrapBundle(bundle []byte) []byte {
	// Combine the ambient host shim, mod bundle, and exported event entry.
	var wrapped bytes.Buffer
	wrapped.WriteString(reactorHeader)
	wrapped.Write(bundle)
	wrapped.WriteString(reactorFooter)
	return wrapped.Bytes()
}

// runCommand runs name args in dir, forwarding combined output to output.
func runCommand(ctx context.Context, dir string, output io.Writer, label, name string, args ...string) error {
	// Execute the command and capture combined output for diagnostics.
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	if output != nil && len(out) > 0 {
		_, _ = output.Write(out)
	}
	if err != nil {
		return errors.Wrapf(err, "%s failed: %s", label, strings.TrimSpace(string(out)))
	}
	return nil
}
