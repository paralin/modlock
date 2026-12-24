package scriptc

import (
	"context"
	"path/filepath"
	"runtime"

	"github.com/paralin/modlock/internal/toolchain"
	"github.com/pkg/errors"
)

// Version is the scriptc release that builds script mods. It comes from the
// paralin/scriptc fork, which carries compiler fixes upstream has not
// released yet.
const Version = "0.5.2-paralin.1"

// compilers maps each system to the name its standalone compiler's release
// asset ends in and the asset's SHA-256.
var compilers = map[string]struct{ system, sum string }{
	"darwin/arm64":  {"darwin-arm64", "896cc0fe4ac6cd76d61487b5f891447ac97ca6e9920e5b02e6882ed88c925139"},
	"linux/amd64":   {"linux-x64-gnu", "d76f6c62955b1cbb04271d8100a00fcffd81262360e940a7c5c2294dd554f0b5"},
	"linux/arm64":   {"linux-arm64-gnu", "adee84cfd17e3297de1b97ed0189f786332c2dd9567affb35b94e1235cc88821"},
	"windows/amd64": {"win32-x64-msvc", "a4865bbd605a336e0ac2252d34c7d76bdf5554073b3916586a754fc3a006dd1f"},
}

// releaseURL is where the release publishes its assets, whose names all start
// with scriptc-.
const releaseURL = "https://github.com/paralin/scriptc/releases/download/v" + Version + "/scriptc-"

// runtimePack is the wasm32-wasi runtime pack, an npm package archive.
var runtimePack = toolchain.Archive{
	URL:    releaseURL + "runtime-wasm32-wasi-" + Version + ".tgz",
	Sum:    "1779a4955d4ebd4f1e39f30feb81745d3eb93ffe39387afb5d846c1ab6cc7aa2",
	Prefix: "package/",
}

// Compiler returns the scriptc compiler for this system and the runtime pack
// it links WebAssembly modules against.
func Compiler(ctx context.Context) (compiler, pack string, err error) {
	// Install this system's compiler and the runtime pack.
	release, ok := compilers[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return "", "", errors.Errorf("scriptc publishes no compiler for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	archive := toolchain.Archive{URL: releaseURL + Version + "-" + release.system + ".tar.gz", Sum: release.sum}
	dir, err := archive.Install(ctx, "scriptc", Version, "compiler")
	if err != nil {
		return "", "", err
	}
	if pack, err = runtimePack.Install(ctx, "scriptc", Version, "runtime-wasm32-wasi"); err != nil {
		return "", "", err
	}

	// Name the compiler as this system runs it.
	compiler = filepath.Join(dir, "bin", "scriptc")
	if runtime.GOOS == "windows" {
		compiler += ".exe"
	}
	return compiler, pack, nil
}
