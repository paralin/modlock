package publish

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/paralin/modlock/internal/fetch"
	"github.com/pkg/errors"
)

// windowsCommand is the release asset that holds the Windows command line.
const windowsCommand = "modlock-windows-amd64.exe"

// playScript runs the mod from the unpacked archive. The command line
// downloads the matching host the first time.
const playScript = "@echo off\r\ncd /d \"%~dp0\"\r\nmodlock.exe play mod\r\nif errorlevel 1 pause\r\n"

// Archive writes a zip players unpack and run on Windows: Play.cmd, the
// command line of release version, and mod under mod/, in one folder named
// for the mod. It returns the archive's path in dir.
func Archive(ctx context.Context, mod *Mod, version, dir string) (string, error) {
	// Find the command line and the mod's files.
	command, err := WindowsCommand(ctx, version)
	if err != nil {
		return "", err
	}
	files, err := mod.Files()
	if err != nil {
		return "", err
	}

	// Write to a file beside the archive, which a failure leaves as it was.
	folder := mod.Manifest.GetSlug() + "-" + mod.Manifest.GetVersion()
	target := filepath.Join(dir, folder+".zip")
	file, err := os.Create(target + ".tmp")
	if err != nil {
		return "", errors.Wrap(err, "write the archive")
	}
	defer os.Remove(target + ".tmp")
	defer file.Close()

	// Write the script, the command line and the mod.
	archive := zip.NewWriter(file)
	if err := addFile(archive, path.Join(folder, "Play.cmd"), strings.NewReader(playScript)); err != nil {
		return "", err
	}
	if err := addPath(archive, path.Join(folder, "modlock.exe"), command); err != nil {
		return "", err
	}
	for _, name := range files {
		if err := addPath(archive, path.Join(folder, "mod", name), filepath.Join(mod.Dir, filepath.FromSlash(name))); err != nil {
			return "", err
		}
	}

	// Finish the archive, then replace any earlier one.
	if err := archive.Close(); err != nil {
		return "", errors.Wrap(err, "write the archive")
	}
	if err := file.Close(); err != nil {
		return "", errors.Wrap(err, "write the archive")
	}
	return target, errors.Wrap(os.Rename(target+".tmp", target), "write the archive")
}

// addFile adds one compressed file to archive.
func addFile(archive *zip.Writer, name string, content io.Reader) error {
	writer, err := archive.Create(name)
	if err != nil {
		return errors.Wrap(err, "write the archive")
	}
	_, err = io.Copy(writer, content)
	return errors.Wrap(err, "write the archive")
}

// addPath adds the file at source to archive as name.
func addPath(archive *zip.Writer, name, source string) error {
	file, err := os.Open(source)
	if err != nil {
		return errors.Wrap(err, "write the archive")
	}
	defer file.Close()
	return addFile(archive, name, file)
}

// WindowsCommand returns the Windows command line of release version: this
// executable on Windows, or the release's copy, downloaded into the user
// cache the first time.
func WindowsCommand(ctx context.Context, version string) (string, error) {
	// Only a published release has a copy to download.
	if runtime.GOOS == "windows" && runtime.GOARCH == "amd64" {
		return os.Executable()
	}
	if !fetch.Published(version) {
		return "", errors.New("this modlock build has no release, so it has no Windows command line to pack")
	}

	// Download it into the cache unless it is there.
	dir, err := fetch.Cache("command", version)
	if err != nil {
		return "", err
	}
	err = fetch.Install(dir, func(staging string) error {
		return fetch.ReleaseFile(ctx, version, windowsCommand, filepath.Join(staging, "modlock.exe"))
	})
	return filepath.Join(dir, "modlock.exe"), err
}

// maxUploadBytes is the largest compressed mod the service takes.
const maxUploadBytes = 96 << 20

// packUpload returns mod packed for the service, or an error when it is larger
// than the service takes.
func packUpload(mod *Mod) ([]byte, error) {
	body, err := packTar(mod)
	if err != nil {
		return nil, err
	}
	if len(body) > maxUploadBytes {
		return nil, errors.New("the built mod exceeds 96 MiB compressed")
	}
	return body, nil
}

// packTar returns mod's shipped files plus any private symbol sidecars as a
// gzip-compressed tar for the Hyperline publishing service.
func packTar(mod *Mod) ([]byte, error) {
	// Write each file into the tar inside the gzip stream.
	files, err := mod.Files()
	if err != nil {
		return nil, err
	}
	files = append(files, mod.SymbolFiles()...)
	var buf bytes.Buffer
	compressed := gzip.NewWriter(&buf)
	archive := tar.NewWriter(compressed)
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(mod.Dir, filepath.FromSlash(name)))
		if err != nil {
			return nil, errors.Wrap(err, "pack the built mod")
		}
		header := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)), ModTime: time.Now()}
		if err := archive.WriteHeader(header); err != nil {
			return nil, err
		}
		if _, err := archive.Write(data); err != nil {
			return nil, err
		}
	}

	// Close both writers so the stream ends cleanly.
	if err := archive.Close(); err != nil {
		return nil, err
	}
	if err := compressed.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
