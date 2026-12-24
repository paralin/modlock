package controllers

import (
	"context"

	"github.com/paralin/modlock/controllers/internal/sdl"
)

// ErrUnavailable is returned by Open when no SDL3 library can be loaded, so a
// client without it runs on and streams no controllers.
var ErrUnavailable = sdl.ErrUnavailable

// The SDL release whose Windows x64 SDL3.dll the reader loads when none sits
// beside the executable.
const (
	// SDLVersion is the release's version.
	SDLVersion = sdl.Version
	// SDLArchive is SDL's published Windows x64 archive of SDLVersion.
	SDLArchive = sdl.ArchiveURL
	// SDLArchiveSHA256 is SDLArchive's pinned checksum, which every download must match.
	SDLArchiveSHA256 = sdl.ArchiveSHA256
)

// LoadSDL loads the SDL3 library at path for every later Open, for an
// application that ships its own copy somewhere the reader does not look,
// such as a directory it unpacks into. It does nothing once a load has
// succeeded.
func LoadSDL(path string) error {
	return sdl.LoadPath(path)
}

// InstallSDL downloads SDLArchive, checks it against SDLArchiveSHA256, and
// writes its SDL3.dll into dir, which it creates whole or not at all. It does
// nothing when dir exists. An application that ships SDL3.dll beside its
// executable calls it at build time.
func InstallSDL(ctx context.Context, dir string) error {
	return sdl.Install(ctx, dir)
}
