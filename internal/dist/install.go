// Package dist downloads the tools and releases the modlock command needs
// into the user cache.
package dist

import (
	"context"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/pkg/errors"
)

// Cache returns the directory under the user cache that holds name.
func Cache(name ...string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", errors.Wrap(err, "locate the cache directory")
	}
	return filepath.Join(append([]string{cache, "modlock"}, name...)...), nil
}

// File writes the body at url to path, creating its directory.
func File(ctx context.Context, url, path string) error {
	body, err := get(ctx, url)
	if err != nil {
		return errors.Wrapf(err, "download %s", url)
	}
	defer body.Close()
	return errors.Wrapf(write(path, body, 0o666), "download %s", url)
}

// get requests url and returns its body, or an error for any answer but 200.
func get(ctx context.Context, url string) (io.ReadCloser, error) {
	// Request the file.
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}

	// Take only a whole answer.
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, errors.Errorf("%s answered %s", url, response.Status)
	}
	return response.Body, nil
}

// filesName names the list of an install's files that Install writes inside
// it last, one slash-separated path per line.
const filesName = ".modlock-files"

// Install fills dir once: it runs fill on a staging path beside dir and moves
// the result into place whole, so an interrupted install never looks
// complete. It does nothing when dir holds every file its install listed, and
// installs it again when a file is gone, as when a cache cleaner deleted
// files and left the directories, or when dir predates the list. Each install
// stages in a directory of its own, so installs of one dir may run at once,
// in one process or several; the first to finish installs, and the rest find
// dir in place. fill may keep scratch files, such as a downloaded archive, at
// staging plus a suffix: they share the private directory, which Install
// removes.
func Install(dir string, fill func(staging string) error) error {
	// A whole install stays.
	if whole(dir) {
		return nil
	}

	// Make a private directory beside dir.
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return errors.Wrapf(err, "install %s", filepath.Base(dir))
	}
	private, err := os.MkdirTemp(filepath.Dir(dir), filepath.Base(dir)+".*.tmp")
	if err != nil {
		return errors.Wrapf(err, "install %s", filepath.Base(dir))
	}
	defer os.RemoveAll(private)

	// Fill a path in it, and list what fill wrote.
	staging := filepath.Join(private, filepath.Base(dir))
	if err := fill(staging); err != nil {
		return err
	}
	if err := listFiles(staging); err != nil {
		return errors.Wrapf(err, "install %s", filepath.Base(dir))
	}

	// Move a damaged install into the private directory, which removes it
	// with the scratch files. Another install may have replaced it already.
	if _, err := os.Stat(dir); err == nil && !whole(dir) {
		if err := os.Rename(dir, filepath.Join(private, "damaged")); err != nil && !whole(dir) {
			return errors.Wrapf(err, "replace the damaged install %s", filepath.Base(dir))
		}
	}

	// Move it into place, unless another install got there first.
	if err := os.Rename(staging, dir); err != nil {
		if whole(dir) {
			return nil
		}
		return errors.Wrapf(err, "install %s", filepath.Base(dir))
	}
	return nil
}

// whole reports whether dir holds every regular file its install listed.
func whole(dir string) bool {
	// A listed file that is gone makes the install damaged.
	list, err := os.ReadFile(filepath.Join(dir, filesName))
	if err != nil {
		return false
	}
	for name := range strings.Lines(string(list)) {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(strings.TrimSuffix(name, "\n"))))
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}

// listFiles writes the list of the regular files under dir, which must be a
// directory, into it.
func listFiles(dir string) error {
	// List regular files alone, by their slash path within dir.
	var list strings.Builder
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		// Skip directories and links.
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		list.WriteString(filepath.ToSlash(name) + "\n")
		return nil
	})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, filesName), []byte(list.String()), 0o644)
}
