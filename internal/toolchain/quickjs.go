package toolchain

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/paralin/modlock/internal/dist"
	"github.com/paralin/modlock/internal/runtimes"
	"github.com/pkg/errors"
)

// quickjsEngine is the QuickJS-ng release the C++ build compiles; its version
// and sum match cmake/runtimes.cmake.
var quickjsEngine = Archive{
	URL:    "https://github.com/quickjs-ng/quickjs/archive/refs/tags/v0.17.0.tar.gz",
	Sum:    "559bc4c420475e55c7ab4510adbc562f55d7524d75e8e89d79ce4bb02f5687d9",
	Prefix: "quickjs-0.17.0/",
}

// QuickJS returns quickjs.wasm compiled from this Modlock's runtime source with
// the zig on PATH, building it into the user cache the first time for each
// runtime source. The C++ build compiles the module the host ships with
// wasi-sdk instead; both compile the same sources with the same flags, so a
// mod runs the same on either.
func QuickJS(ctx context.Context) (string, error) {
	// Name the build by the engine and the runtime's sources.
	key := sha256.New()
	key.Write([]byte(quickjsEngine.Sum))
	err := fs.WalkDir(runtimes.QuickJS, ".", func(name string, entry fs.DirEntry, err error) error {
		// Add each source file.
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := runtimes.QuickJS.ReadFile(name)
		key.Write(data)
		return err
	})
	if err != nil {
		return "", err
	}
	dir, err := dist.Cache("quickjs", hex.EncodeToString(key.Sum(nil))[:16])
	if err != nil {
		return "", err
	}

	// Compile it once.
	if err := dist.Install(dir, func(staging string) error { return buildQuickJS(ctx, staging) }); err != nil {
		return "", errors.Wrap(err, "build the QuickJS runtime")
	}
	return filepath.Join(dir, "quickjs.wasm"), nil
}

// buildQuickJS compiles quickjs.wasm into dir from the QuickJS-ng release and
// the runtime's sources.
func buildQuickJS(ctx context.Context, dir string) error {
	// Find the compiler first, so a missing one fails before any download.
	zig, err := exec.LookPath("zig")
	if err != nil {
		return errors.New("zig is not on PATH")
	}

	// Unpack QuickJS-ng and the runtime's sources beside dir.
	engine, runtime := dir+".quickjs", dir+".runtime"
	if err := quickjsEngine.Unpack(ctx, dir+".tar.gz", engine); err != nil {
		return err
	}
	if err := os.CopyFS(runtime, runtimes.QuickJS); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	// Compile the reactor with the C++ build's flags.
	compile := exec.CommandContext(ctx, zig, "cc", "--target=wasm32-wasi", "-O2", "-s", "-mexec-model=reactor",
		"-D_GNU_SOURCE", "-I"+engine, "-Wl,-z,stack-size=2097152",
		"-o", filepath.Join(dir, "quickjs.wasm"),
		filepath.Join(engine, "dtoa.c"), filepath.Join(engine, "libregexp.c"),
		filepath.Join(engine, "libunicode.c"), filepath.Join(engine, "quickjs.c"),
		filepath.Join(runtime, "quickjs", "runtime.c"))
	if output, err := compile.CombinedOutput(); err != nil {
		return errors.Errorf("zig cc: %v\n%s", err, bytes.TrimSpace(output))
	}
	return nil
}
