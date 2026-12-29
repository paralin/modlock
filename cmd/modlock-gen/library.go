//go:build library

package main

import (
	"context"
	"path/filepath"

	"github.com/paralin/modlock/js"
)

// buildLibrary builds the TypeScript library and the interface renderer from
// this checkout into js/built, which the command line built next embeds.
func buildLibrary(ctx context.Context) error {
	return js.Build(ctx, ".", filepath.Join("js", js.Built))
}
