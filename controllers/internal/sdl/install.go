package sdl

import (
	"context"
	"path/filepath"

	"github.com/paralin/modlock/internal/fetch"
)

// Version is the SDL release that Install downloads.
const Version = "3.4.20"

// SDL's published Windows x64 archive and its pinned checksum.
const (
	// ArchiveURL is SDL's published Windows x64 archive of Version.
	ArchiveURL = "https://github.com/libsdl-org/SDL/releases/download/release-" + Version + "/SDL3-" + Version + "-win32-x64.zip"
	// ArchiveSHA256 is ArchiveURL's pinned checksum, which every download must match.
	ArchiveSHA256 = "368bed8b24e44ad9ea372990814f2343fcfb9e468abb7f8f4a3bc146c7304752"
)

// Install downloads ArchiveURL, checks it against ArchiveSHA256, and
// writes its SDL3.dll into dir, which it creates whole or not at all. It does
// nothing when dir exists.
func Install(ctx context.Context, dir string) error {
	return fetch.Install(dir, func(staging string) error {
		// Download the archive beside the staging directory and check it.
		archive := staging + ".zip"
		if err := fetch.File(ctx, ArchiveURL, archive); err != nil {
			return err
		}
		if err := fetch.Verify(archive, ArchiveSHA256); err != nil {
			return err
		}

		// Take the library out of it.
		return fetch.Unzip(archive, "SDL3.dll", filepath.Join(staging, "SDL3.dll"))
	})
}
