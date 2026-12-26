package project

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pkg/errors"
)

// TestSkip checks what a watch ignores: the build, installed packages, hidden
// files and logs at any depth, whatever the directories above the project are
// named.
func TestSkip(t *testing.T) {
	p := &Project{Dir: filepath.Join(t.TempDir(), ".work", "build", "duel")}
	for name, want := range map[string]bool{
		".": false, "main.ts": false, "src/build/part.ts": false, "content/layout/hud.xml": false, "log": false,
		"build": true, "build/mod.js": true, "node_modules/modlock/index.d.ts": true,
		".git/HEAD": true, "src/.main.ts.swp": true, "server.log": true, "src/run.log": true,
	} {
		if got := p.skip(filepath.Join(p.Dir, filepath.FromSlash(name))); got != want {
			t.Errorf("skip(%q) = %v, want %v", name, got, want)
		}
	}
}

// TestWatch reports a source that changes, one in a directory made while it
// watches included, and ends with its context.
func TestWatch(t *testing.T) {
	// Watch a project.
	p := &Project{Dir: t.TempDir()}
	putFile(t, p.Dir, "main.ts", "")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	changed, ended := make(chan struct{}, 1), make(chan error, 1)
	go func() {
		ended <- p.Watch(ctx, func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		})
	}()

	// Save name until the watch reports it: a save may come before the watch
	// covers its directory.
	save := func(name string) {
		t.Helper()
		for range 20 {
			putFile(t, p.Dir, name, "saved")
			select {
			case <-changed:
				return
			case err := <-ended:
				t.Fatalf("the watch ended: %v", err)
			case <-time.After(5 * settle):
			}
		}
		t.Fatalf("no save of %s was reported", name)
	}
	save("main.ts")
	save("src/table.worker.ts")

	// Ending the context ends the watch.
	cancel()
	if err := <-ended; !errors.Is(err, context.Canceled) {
		t.Errorf("ended with %v, want canceled", err)
	}
}

// TestWatchMissing fails for a project that is not there.
func TestWatchMissing(t *testing.T) {
	p := &Project{Dir: filepath.Join(t.TempDir(), "gone")}
	if err := p.Watch(t.Context(), func() {}); !os.IsNotExist(errors.Cause(err)) {
		t.Errorf("got %v, want a missing directory", err)
	}
}

func putFile(t *testing.T, dir, rel, content string) string {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}
