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
	"time"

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

// stallTimeout is how long a download may go without receiving anything
// before it fails. A connection that a computer lost while asleep or while it
// changed networks can otherwise stay silent for good.
const stallTimeout = 30 * time.Second

// File writes the body at url to path, creating its directory. It fails when
// the server sends nothing for stallTimeout.
func File(ctx context.Context, url, path string) error {
	return errors.Wrapf(download(ctx, url, path, stallTimeout), "download %s", url)
}

// download writes the body at url to path as File does, and fails once the
// server has sent nothing for stall.
func download(ctx context.Context, url, path string, stall time.Duration) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	silence := time.AfterFunc(stall, func() {
		cancel(errors.Errorf("the server sent nothing for %s", stall))
	})
	defer silence.Stop()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return cause(ctx, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return errors.New(response.Status)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	arrived := writerFunc(func(data []byte) (int, error) {
		silence.Reset(stall)
		return len(data), nil
	})
	if _, err := io.Copy(io.MultiWriter(file, arrived), response.Body); err != nil {
		return cause(ctx, err)
	}
	return file.Close()
}

// cause returns why ctx ended, or err while it has not.
func cause(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

// writerFunc is a function that serves as an io.Writer.
type writerFunc func(data []byte) (int, error)

// Write calls f.
func (f writerFunc) Write(data []byte) (int, error) { return f(data) }

// get requests url and returns its body, or an error for any answer but 200.
func get(ctx context.Context, url string) (io.ReadCloser, error) {
	ctx, cancel := context.WithTimeout(ctx, stallTimeout)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		cancel()
		return nil, err
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		cancel()
		return nil, err
	}

	// Take only a whole answer.
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		cancel()
		return nil, errors.Errorf("%s answered %s", url, response.Status)
	}
	return &cancelReader{ReadCloser: response.Body, cancel: cancel}, nil
}

type cancelReader struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelReader) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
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
