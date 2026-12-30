// Package bloodjsbuild compiles a bundled Modlock script to WebAssembly through
// BloodJS's direct hybrid AOT backend (`bloodjs aot wasm --direct`) using a
// build-once `bloodjs-rt[-core].wasm` runtime base and Binaryen `wasm-merge`.
package bloodjsbuild

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/paralin/modlock/project/internal/scriptc/binaryen"
	"github.com/pkg/errors"
)

// Options configures a BloodJS AOT WebAssembly build.
type Options struct {
	// BloodJSRoot is the BloodJS workspace directory (defaults to BLOODJS_ROOT).
	BloodJSRoot string
	// BloodBin is the Blood compiler executable used only to build a missing runtime base once (defaults to BLOOD_BIN or "blood").
	BloodBin string
	// BloodJSBin is the bloodjs CLI executable (defaults to BLOODJS_BIN).
	BloodJSBin string
	// RuntimeWasm overrides the prebuilt full `bloodjs-rt.wasm` base path (defaults to BLOODJS_RT_WASM).
	RuntimeWasm string
	// RuntimeCoreWasm overrides the prebuilt no-Intl `bloodjs-rt-core.wasm` base path (defaults to BLOODJS_RT_CORE_WASM).
	RuntimeCoreWasm string
}

// Compile wraps bundle (a Modlock QuickJS bundle) with Modlock's host_call /
// host_read transport shim and runs `bloodjs aot wasm --direct` against the
// prebuilt `bloodjs-rt[-core].wasm` runtime base, producing a standalone
// wasm32-unknown-unknown reactor importing `modlock.host_call`/`modlock.host_read`
// and exporting `memory`, `_initialize`, and `modlock_event` with zero per-mod
// `blood build`, `clang`, or `reactor.c` steps.
func Compile(ctx context.Context, bundle []byte, opts Options, output io.Writer) ([]byte, error) {
	// Resolve the BloodJS workspace, CLI binary, Binaryen directory, and prebuilt runtime base.
	root, bloodBin, bloodjsBin, err := resolveTools(opts)
	if err != nil {
		return nil, err
	}
	binDir := ensureBinaryenDir(ctx)
	noIntl := !bytes.Contains(bundle, []byte("Intl"))
	rtWasm, err := ensureRuntimeWasm(ctx, root, bloodBin, bloodjsBin, binDir, opts, noIntl, output)
	if err != nil {
		return nil, err
	}

	// Stage the wrapped Modlock reactor entry in a temporary directory.
	tmpDir, err := os.MkdirTemp("", "bloodjs-direct-")
	if err != nil {
		return nil, errors.Wrap(err, "create bloodjs direct temp directory")
	}
	defer os.RemoveAll(tmpDir)

	entryPath := filepath.Join(tmpDir, "entry.ts")
	if err := os.WriteFile(entryPath, wrapBundle(bundle), 0o644); err != nil {
		return nil, errors.Wrap(err, "write bloodjs aot entry")
	}

	// Emit user_tir.wasm, optimize user native Wasm with -O3, and merge with rtWasm.
	outWasm := filepath.Join(tmpDir, "mod.wasm")
	aotArgs := buildDirectArgs(entryPath, outWasm, rtWasm, noIntl)
	if err := runCommand(ctx, "", binDir, output, "bloodjs aot wasm --direct", bloodjsBin, aotArgs...); err != nil {
		return nil, err
	}

	// Read and return the compiled standalone WebAssembly reactor.
	wasmBytes, err := os.ReadFile(outWasm)
	if err != nil {
		return nil, errors.Wrap(err, "read compiled wasm module")
	}
	return wasmBytes, nil
}

// buildDirectArgs constructs the `bloodjs aot wasm --direct` CLI argument slice.
func buildDirectArgs(entryPath, outWasm, rtWasm string, noIntl bool) []string {
	args := []string{
		"aot", "wasm", entryPath,
		"-o", outWasm,
		"--direct",
		"--wasm-cdylib",
		"--wasm-opt", "O3",
		"--import-module", "modlock",
		"--export-prefix", "modlock_",
		"--runtime-wasm", rtWasm,
	}
	if noIntl {
		args = append(args, "--no-intl")
	}
	return args
}

// ensureRuntimeWasm resolves an existing prebuilt `bloodjs-rt[-core].wasm` base or
// builds it once into `<root>/runtime/` when absent.
func ensureRuntimeWasm(ctx context.Context, root, bloodBin, bloodjsBin, binDir string, opts Options, noIntl bool, output io.Writer) (string, error) {
	// Honor explicit option or environment overrides first.
	if noIntl {
		if p := firstNonEmpty(opts.RuntimeCoreWasm, os.Getenv("BLOODJS_RT_CORE_WASM")); p != "" {
			return p, nil
		}
	} else {
		if p := firstNonEmpty(opts.RuntimeWasm, os.Getenv("BLOODJS_RT_WASM")); p != "" {
			return p, nil
		}
	}

	// Reuse cached build-once runtime base inside `<root>/runtime/` or beside `bloodjsBin`.
	pkgName := "bloodjs_rt"
	fileName := "bloodjs-rt.wasm"
	if noIntl {
		pkgName = "bloodjs_rt_core"
		fileName = "bloodjs-rt-core.wasm"
	}
	if bloodjsBin != "" {
		binParent := filepath.Dir(bloodjsBin)
		for _, cand := range []string{
			filepath.Join(binParent, fileName),
			filepath.Join(binParent, "..", "runtime", fileName),
		} {
			if _, err := os.Stat(cand); err == nil {
				return cand, nil
			}
		}
	}
	if root == "" {
		return "", errors.Errorf("prebuilt %s not found; set BLOODJS_ROOT or BLOODJS_RT_CORE_WASM", fileName)
	}
	cached := filepath.Join(root, "runtime", fileName)
	if _, err := os.Stat(cached); err == nil {
		return cached, nil
	}

	// Build the reusable runtime base once into an atomic temp file and polish with wasm-opt when present.
	tmpOut := cached + ".tmp"
	if err := runCommand(ctx, root, binDir, output, "blood build "+pkgName, bloodBin,
		"build", pkgName,
		"--target", "wasm32-unknown-unknown",
		"--emit", "cdylib",
		"--release",
		"--opt", "z",
		"--lto", "full",
		"-o", tmpOut,
	); err != nil {
		_ = os.Remove(tmpOut)
		return "", err
	}
	wasmOpt := findWasmOpt(binDir)
	if wasmOpt != "" {
		_ = runCommand(ctx, "", binDir, output, "wasm-opt -Os "+pkgName, wasmOpt,
			"-Os",
			"--merge-similar-functions",
			"--strip-debug",
			"--strip-producers",
			"--enable-bulk-memory",
			"--enable-nontrapping-float-to-int",
			"--enable-multivalue",
			"--enable-simd",
			"--enable-sign-ext",
			tmpOut, "-o", tmpOut,
		)
	}
	if err := os.Rename(tmpOut, cached); err != nil {
		_ = os.Remove(tmpOut)
		return "", errors.Wrap(err, "install prebuilt runtime wasm base")
	}
	return cached, nil
}

// ensureBinaryenDir returns the directory containing Modlock's cached Binaryen tools
// when `wasm-merge` or `wasm-opt` is not already on PATH.
func ensureBinaryenDir(ctx context.Context) string {
	if _, err := exec.LookPath("wasm-merge"); err == nil {
		if _, err2 := exec.LookPath("wasm-opt"); err2 == nil {
			return ""
		}
	}
	wasmOpt, err := binaryen.WasmOpt(ctx)
	if err != nil || wasmOpt == "" {
		return ""
	}
	return filepath.Dir(wasmOpt)
}

// findWasmOpt returns a usable `wasm-opt` executable from binDir or PATH.
func findWasmOpt(binDir string) string {
	if binDir != "" {
		cand := filepath.Join(binDir, "wasm-opt")
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	if p, err := exec.LookPath("wasm-opt"); err == nil {
		return p
	}
	return ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// resolveTools returns the BloodJS workspace path, Blood compiler binary, and
// bloodjs CLI binary from opts, environment defaults, or PATH.
func resolveTools(opts Options) (root, bloodBin, bloodjsBin string, err error) {
	// Resolve the BloodJS workspace root (optional when runtime wasm path is explicitly set or beside bloodjs).
	root = firstNonEmpty(opts.BloodJSRoot, os.Getenv("BLOODJS_ROOT"))

	// Resolve the Blood compiler and bloodjs CLI binaries.
	bloodBin = firstNonEmpty(opts.BloodBin, os.Getenv("BLOOD_BIN"), "blood")
	bloodjsBin = firstNonEmpty(opts.BloodJSBin, os.Getenv("BLOODJS_BIN"))
	if bloodjsBin == "" {
		if looked, lookErr := exec.LookPath("bloodjs"); lookErr == nil {
			bloodjsBin = looked
		}
	}
	if bloodjsBin == "" {
		return "", "", "", errors.New("bloodjs CLI not found; set BLOODJS_BIN or install bloodjs on PATH")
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

// runCommand runs name args in dir with optional extraBinDir prepended to PATH,
// forwarding combined output to output.
func runCommand(ctx context.Context, dir, extraBinDir string, output io.Writer, label, name string, args ...string) error {
	// Execute the command and capture combined output for diagnostics.
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if extraBinDir != "" {
		cmd.Env = append(os.Environ(), "PATH="+extraBinDir+string(os.PathListSeparator)+os.Getenv("PATH"))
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
