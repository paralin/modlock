package toolchain

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/pkg/errors"
)

// BinaryenVersion is the Binaryen release that optimizes modules.
const BinaryenVersion = "version_133"

// binaryenReleases maps each system to the name its release asset ends in and
// the asset's SHA-256.
var binaryenReleases = map[string]struct{ system, sum string }{
	"darwin/arm64":  {"arm64-macos", "ad66da82ac13f163e424b1643f16c6dfcccc98b5966296b43e52d3cab04f84a8"},
	"linux/amd64":   {"x86_64-linux", "2dc9c7813f5375db93d96ead4b78222fcc3e2677bbb832297af4797782a37489"},
	"linux/arm64":   {"aarch64-linux", "89c07ea56faf38d0fbecf36ca8ec0721756716185f265b568e133d427f299bf8"},
	"windows/amd64": {"x86_64-windows", "17a2cbeac6b5693c5fbafab3838d3c65fd9c1eb38b05f5baec6c657e8c84995b"},
}

// WasmOpt returns the path of Binaryen's wasm-opt for this system,
// downloading the release into the user cache the first time.
func WasmOpt(ctx context.Context) (string, error) {
	// Find this system's release.
	release, ok := binaryenReleases[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return "", errors.Errorf("binaryen publishes no release for %s/%s", runtime.GOOS, runtime.GOARCH)
	}

	// Install the tools below its directory.
	name := "binaryen-" + BinaryenVersion
	dir, err := Archive{
		URL:    "https://github.com/WebAssembly/binaryen/releases/download/" + BinaryenVersion + "/" + name + "-" + release.system + ".tar.gz",
		Sum:    release.sum,
		Prefix: name + "/",
	}.Install(ctx, "binaryen", BinaryenVersion)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "bin", executable("wasm-opt")), nil
}

// optimizeFeatures are the WebAssembly features Optimize lets wasm-opt use:
// those a scriptc module already uses and the Modlock host accepts. Binaryen's
// own default of every feature writes encodings the host cannot read, such as
// compact imports, which left a mod's module unloadable.
var optimizeFeatures = []string{
	"--enable-bulk-memory",
	"--enable-nontrapping-float-to-int",
	"--enable-sign-ext",
	"--enable-mutable-globals",
	"--enable-multivalue",
	"--enable-reference-types",
	"--enable-simd",
}

// Optimize returns wasm after wasm-opt's -O2 passes, which shrink a scriptc
// module by about a fifth in seconds. The passes keep the module's imports
// and exports.
func Optimize(ctx context.Context, wasm []byte) ([]byte, error) {
	// Install wasm-opt.
	tool, err := WasmOpt(ctx)
	if err != nil {
		return nil, err
	}

	// Write the module to a temporary directory.
	dir, err := os.MkdirTemp("", "modlock-wasm-opt-")
	if err != nil {
		return nil, errors.Wrap(err, "optimize the module")
	}
	defer os.RemoveAll(dir)
	input, output := filepath.Join(dir, "in.wasm"), filepath.Join(dir, "out.wasm")
	if err := os.WriteFile(input, wasm, 0o644); err != nil {
		return nil, errors.Wrap(err, "optimize the module")
	}

	// Run wasm-opt over it, keeping debug names so the caller can extract a
	// private symbol sidecar before stripping the name section. Binaryen's
	// parallel -O2 passes race on large modules and crash (segfaults, SIGFPE,
	// assertion failures), more often under load. One thread passes every run
	// and makes the output reproducible.
	cmd := exec.CommandContext(ctx, tool, append(append([]string{"-O2", "-g"}, optimizeFeatures...), input, "-o", output)...)
	cmd.Env = os.Environ()
	if _, set := os.LookupEnv("BINARYEN_CORES"); !set {
		cmd.Env = append(cmd.Env, "BINARYEN_CORES=1")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, errors.Wrapf(err, "wasm-opt: %s", bytes.TrimSpace(stderr.Bytes()))
	}

	// Read the optimized module back.
	return os.ReadFile(output)
}
