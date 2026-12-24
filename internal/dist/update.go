package dist

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/pkg/errors"
)

// Asset returns the name of the release file that holds the command line for
// this computer.
func Asset() string {
	name := "modlock-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

// Executable returns the file of the running command line, through any
// symbolic link that names it.
func Executable() (string, error) {
	// Resolve the link a package manager or the player put on the PATH.
	exe, err := os.Executable()
	if err != nil {
		return "", errors.Wrap(err, "find the modlock executable")
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", errors.Wrap(err, "find the modlock executable")
	}
	return resolved, nil
}

// Update replaces the executable at exe with the command line of version, a
// release or a build of master. It downloads the new file beside exe, runs it
// once to check that it starts and names version, and only then renames it
// into place, so a failed or interrupted update leaves the old command line
// working. An error wrapping fs.ErrPermission means exe's directory is not
// writable.
func Update(ctx context.Context, version, exe string) error {
	// Keep the old file's permissions.
	mode := fs.FileMode(0o755)
	if info, err := os.Stat(exe); err == nil {
		mode = info.Mode().Perm() | 0o100
	}

	// Download the release's file beside exe.
	staged := stagedPath(exe)
	defer os.Remove(staged)
	if err := ReleaseFile(ctx, version, Asset(), staged); err != nil {
		return err
	}
	if err := os.Chmod(staged, mode); err != nil {
		return errors.Wrap(err, "install the update")
	}

	// Check that the new file runs on this computer as the release asked for.
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	output, err := exec.CommandContext(checkCtx, staged, "--version").Output()
	if err != nil {
		return errors.Wrapf(err, "the downloaded %s does not run", Asset())
	}
	switch {
	case bytes.Contains(output, []byte(version)):
		return swap(staged, exe)
	case Master(version):
		return errors.New("master's build is being replaced right now; run modlock update again in a minute")
	default:
		return errors.Errorf("the downloaded %s reports %q, not %s", Asset(), strings.TrimSpace(string(output)), version)
	}
}

// stagedPath names the file an update prepares beside exe, which keeps the
// rename within one filesystem. It keeps exe's extension, which Windows runs
// it by.
func stagedPath(exe string) string {
	ext := filepath.Ext(exe)
	return filepath.Join(filepath.Dir(exe), "."+strings.TrimSuffix(filepath.Base(exe), ext)+".update"+ext)
}

// swap renames staged over exe. Windows cannot replace a running executable,
// but it can rename one, so there the old file moves aside first and Clean
// removes it on a later run.
func swap(staged, exe string) error {
	// Replace the file in one step where the system allows it.
	if runtime.GOOS != "windows" {
		return errors.Wrap(os.Rename(staged, exe), "install the update")
	}

	// Move the running file aside, and back again if the new one cannot take
	// its place.
	old := previous(exe)
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return errors.Wrap(err, "install the update")
	}
	if err := os.Rename(staged, exe); err != nil {
		_ = os.Rename(old, exe)
		return errors.Wrap(err, "install the update")
	}
	return nil
}

// Clean removes the file an update on Windows moved aside, once the command
// line that ran from it has exited. It does nothing elsewhere.
func Clean() {
	if runtime.GOOS != "windows" {
		return
	}
	if exe, err := Executable(); err == nil {
		_ = os.Remove(previous(exe))
	}
}

// previous names the file an update on Windows moves the old executable to.
func previous(exe string) string {
	return filepath.Join(filepath.Dir(exe), "."+filepath.Base(exe)+".old")
}
