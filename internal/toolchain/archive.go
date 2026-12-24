package toolchain

import (
	"context"

	"github.com/paralin/modlock/internal/dist"
	"github.com/pkg/errors"
)

// Archive is a pinned release asset, a gzipped tar archive.
type Archive struct {
	// URL is where the asset is published.
	URL string
	// Sum is its SHA-256.
	Sum string
	// Prefix is the directory in the archive to unpack, with its final slash,
	// or empty for all of it.
	Prefix string
}

// Install returns the directory of the user cache that name spells, holding
// the archive's files, downloading them the first time.
func (a Archive) Install(ctx context.Context, name ...string) (string, error) {
	// Fill the directory the first time it is asked for.
	dir, err := dist.Cache(name...)
	if err != nil {
		return "", err
	}
	err = dist.Install(dir, func(staging string) error {
		return a.Unpack(ctx, staging+".tar.gz", staging)
	})
	return dir, errors.Wrapf(err, "install %s", name[0])
}

// Unpack downloads the archive to the file path, checks its sum and writes
// its files into dir.
func (a Archive) Unpack(ctx context.Context, path, dir string) error {
	if err := dist.File(ctx, a.URL, path); err != nil {
		return err
	}
	if err := dist.Verify(path, a.Sum); err != nil {
		return err
	}
	return dist.UntarTree(path, a.Prefix, dir)
}
