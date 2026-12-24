// Package toolchain downloads and runs the tools that build mods. It takes
// pinned npm packages from the registry: the TypeScript checker and the
// packages the TypeScript library bundles.
package toolchain

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"runtime"

	"github.com/paralin/modlock/internal/dist"
	"github.com/pkg/errors"
)

// TsgoVersion is the TypeScript native preview that checks script mods and
// declares the library.
const TsgoVersion = "7.0.0-dev.20260707.2"

// Package returns the directory holding the npm package name at version,
// downloading it from the registry into the user cache the first time.
func Package(ctx context.Context, name, version string) (string, error) {
	// Download and unpack the package the first time it is asked for.
	dir, err := dist.Cache("npm", name+"@"+version)
	if err != nil {
		return "", err
	}
	err = dist.Install(dir, func(staging string) error {
		return unpack(ctx, name, version, staging+".tgz", staging)
	})
	if err != nil {
		return "", errors.Wrapf(err, "install %s", name)
	}
	return dir, nil
}

// unpack downloads the registry's archive of name at version to archive, then
// unpacks the package into dir.
func unpack(ctx context.Context, name, version, archive, dir string) error {
	defer os.Remove(archive)
	url := "https://registry.npmjs.org/" + name + "/-/" + path.Base(name) + "-" + version + ".tgz"
	if err := dist.File(ctx, url, archive); err != nil {
		return err
	}
	return dist.UntarTree(archive, "package/", dir)
}

// Tsgo returns the TypeScript checker for this system.
func Tsgo(ctx context.Context) (string, error) {
	dir, err := Package(ctx, "@typescript/native-preview-"+host(), TsgoVersion)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "lib", executable("tsgo")), nil
}

// host names this system's platform and architecture as npm does.
func host() string {
	// Map Go's names to npm's where they differ.
	system := map[string]string{"windows": "win32"}[runtime.GOOS]
	if system == "" {
		system = runtime.GOOS
	}
	arch := map[string]string{"amd64": "x64"}[runtime.GOARCH]
	if arch == "" {
		arch = runtime.GOARCH
	}
	return system + "-" + arch
}

// executable returns the file name of the command name on this system.
func executable(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}
