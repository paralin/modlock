package server

import (
	"context"
	"os"
	"path/filepath"

	"github.com/paralin/modlock/js"
	"github.com/paralin/modlock/session/mount"
)

// ReadRenderer returns the built renderer the game draws the mods' interfaces
// with, from the installed library.
func ReadRenderer(ctx context.Context) (*mount.Renderer, error) {
	// Read both of its files from the library.
	library, err := js.Library(ctx)
	if err != nil {
		return nil, err
	}
	script, err := os.ReadFile(filepath.Join(library, js.Renderer))
	if err != nil {
		return nil, err
	}
	layout, err := os.ReadFile(filepath.Join(library, js.LayoutLibrary))
	if err != nil {
		return nil, err
	}
	return &mount.Renderer{Script: script, Layout: layout}, nil
}
