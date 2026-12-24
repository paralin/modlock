// Package python holds the modlock library that Python mods import as
// modlock, and downloads the Pyright checker and the Node.js that runs it.
//
// modlock-gen writes modlock/__init__.py from the schema and library.py, and
// modlock/console.py and modlock/entities.py from the game dump, which a mod
// imports only when it asks for them. The other modules and the runtime
// bridge's stub _modlock.pyi are handwritten.
package python

import (
	"context"
	"embed"
	"path/filepath"
	"runtime"

	"github.com/paralin/modlock/internal/dist"
	"github.com/paralin/modlock/internal/toolchain"
	"github.com/pkg/errors"
)

// Library holds the library's package under modlock/ and the stub
// _modlock.pyi.
//
//go:embed modlock/*.py _modlock.pyi
var Library embed.FS

// PyrightVersion is the Pyright release that checks mods.
const PyrightVersion = "1.1.414"

// NodeVersion is the Node.js release that runs Pyright.
const NodeVersion = "24.21.0"

// nodes maps each system and architecture to its Node.js archive's platform
// and SHA-256.
var nodes = map[string]struct{ platform, sum string }{
	"darwin/amd64":  {"darwin-x64", "1462cb3b3046b815cf8ea436d3da450ec1a9f11dac7e5a46b0ada5305d7e8097"},
	"darwin/arm64":  {"darwin-arm64", "bed7eea5325e1108f32ce5228ddd6a5f0f08a499ee42aa7442aea583702f6057"},
	"linux/amd64":   {"linux-x64", "6e1db87ef58b8819e5d5402eff1536491b18edd8eb7bee5ef7897876e88dc5ff"},
	"linux/arm64":   {"linux-arm64", "724282c3b43aec998aa9527380465b45d229e021b58035f5f4f63095eabfe5d5"},
	"windows/amd64": {"win-x64", "158f7685b44de51f6c0df1d153526cbcd3e1bc739a8dfc607721cef75de9e541"},
	"windows/arm64": {"win-arm64", "8779b1bde1d39f8d420e3b57aa657b39891af434d3de44a919044cec06785921"},
}

// Checker returns Node.js and the Pyright script it runs, downloading both
// into the user cache the first time.
func Checker(ctx context.Context) (node, pyright string, err error) {
	// Install Node.js first, then the package it runs.
	node, err = Node(ctx)
	if err != nil {
		return "", "", err
	}
	dir, err := toolchain.Package(ctx, "pyright", PyrightVersion)
	if err != nil {
		return "", "", err
	}
	return node, filepath.Join(dir, "index.js"), nil
}

// Node returns the Node.js executable for this system.
func Node(ctx context.Context) (string, error) {
	// Find the release for this system.
	release, ok := nodes[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return "", errors.Errorf("Node.js publishes no build for %s/%s", runtime.GOOS, runtime.GOARCH)
	}

	// Name the archive and the executable in it.
	base := "node-v" + NodeVersion + "-" + release.platform
	archive, name, executable := base+".tar.gz", base+"/bin/node", "node"
	unpack := dist.Untar
	if runtime.GOOS == "windows" {
		archive, name, executable = base+".zip", base+"/node.exe", "node.exe"
		unpack = dist.Unzip
	}

	// Download it into the user cache unless the cache holds it.
	dir, err := dist.Cache("node", NodeVersion)
	if err != nil {
		return "", err
	}
	err = dist.Install(dir, func(staging string) error {
		// Check the archive against its pinned sum before unpacking it.
		downloaded := staging + filepath.Ext(archive)
		url := "https://nodejs.org/dist/v" + NodeVersion + "/" + archive
		if err := dist.File(ctx, url, downloaded); err != nil {
			return err
		}
		if err := dist.Verify(downloaded, release.sum); err != nil {
			return err
		}
		return unpack(downloaded, name, filepath.Join(staging, executable))
	})
	if err != nil {
		return "", errors.Wrap(err, "install Node.js")
	}
	return filepath.Join(dir, executable), nil
}
