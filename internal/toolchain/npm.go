// Package toolchain installs and runs the compilers, checkers and bundlers that
// build mods.
package toolchain

import (
	"context"
	"path"

	"github.com/paralin/modlock/internal/dist"
	"github.com/pkg/errors"
)

// Package returns the directory holding the npm package name at version,
// downloading it from the registry into the user cache the first time.
func Package(ctx context.Context, name, version string) (string, error) {
	// Name the package's directory in the cache.
	dir, err := dist.Cache("npm", name+"@"+version)
	if err != nil {
		return "", err
	}

	// Download and unpack the registry's archive unless the cache holds it.
	err = dist.Install(dir, func(staging string) error {
		// Keep the archive beside the staging path, which Install removes.
		archive := staging + ".tgz"
		url := "https://registry.npmjs.org/" + name + "/-/" + path.Base(name) + "-" + version + ".tgz"
		if err := dist.File(ctx, url, archive); err != nil {
			return err
		}
		return dist.UntarTree(archive, "package/", staging)
	})
	if err != nil {
		return "", errors.Wrapf(err, "install %s", name)
	}
	return dir, nil
}
