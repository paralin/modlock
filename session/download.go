package session

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"

	"github.com/paralin/modlock/internal/dist"
	"github.com/pkg/errors"
)

// HostArchive is the release asset that holds the Windows host.
const HostArchive = "modlock-host-windows-x64.zip"

// DownloadHost returns modlock-host.exe from the release tagged version,
// downloading and extracting it into the user cache the first time.
func DownloadHost(ctx context.Context, version string) (string, error) {
	// Only a released build has a host to download.
	if !dist.Published(version) {
		return "", errors.New("this modlock build has no release; set MODLOCK_HOST to modlock-host.exe")
	}

	// Install the host into its cache directory once.
	dir, err := dist.Cache("host", version)
	if err != nil {
		return "", err
	}
	err = dist.Install(dir, func(staging string) error {
		// Download the archive beside the staging directory, then unpack it.
		archive := staging + ".zip"
		if err := dist.ReleaseFile(ctx, version, HostArchive, archive); err != nil {
			return err
		}
		return extract(archive, staging)
	})
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "modlock-host.exe"), nil
}

// extract unpacks the zip archive at path into dir. An entry that names a
// place outside dir makes the archive unreadable.
func extract(path, dir string) error {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return errors.Wrap(err, "open the host archive")
	}
	defer archive.Close()
	return errors.Wrap(os.CopyFS(dir, archive), "extract the host")
}
