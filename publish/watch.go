package publish

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/pkg/errors"
)

// sessionSettle is how long the session file stays unchanged before
// WatchSession reports it. A save truncates the file before it writes it, so
// reading at the first event could see the file empty.
const sessionSettle = 50 * time.Millisecond

// WatchSession calls changed after the saved session at path is written or
// removed, once per burst of changes, until ctx ends. It watches the file's
// directory, creating it, so a session saved later is seen too. It also calls
// changed once the watch is in place, since the file may have changed before
// it was.
func WatchSession(ctx context.Context, path string, changed func()) error {
	// Watch the directory, which outlives the file.
	path = filepath.Clean(path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return errors.Wrap(err, "watch the saved sign-in")
	}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return errors.Wrap(err, "watch the saved sign-in")
	}
	defer watcher.Close()
	if err := watcher.Add(filepath.Dir(path)); err != nil {
		return errors.Wrap(err, "watch the saved sign-in")
	}

	// Report each burst on the file once it settles, starting with whatever
	// changed before the watch.
	timer := time.NewTimer(0)
	for {
		select {
		case <-ctx.Done():
			return context.Canceled
		case err := <-watcher.Errors:
			// Lost events may include the file's, so read it again; any
			// other failure ends the watch.
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				timer.Reset(sessionSettle)
				continue
			}
			return errors.Wrap(err, "watch the saved sign-in")
		case event := <-watcher.Events:
			if filepath.Clean(event.Name) == path {
				timer.Reset(sessionSettle)
			}
		case <-timer.C:
			changed()
		}
	}
}
