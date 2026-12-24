package render

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
	"github.com/paralin/modlock/internal/studio"
)

// TestDrawEndsWithItsBrowser gives up when the browser leaves before it drew
// every shot, and when the command is interrupted while a person has yet to
// open the page.
func TestDrawEndsWithItsBrowser(t *testing.T) {
	// Draw one shot that no page ever asks for.
	work := &job{page: t.TempDir(), assets: studio.Unavailable(errors.New("no game"))}
	work.add(&studio.Shot{}, Picture{File: "a.png", Subject: "a"})
	draw := func(ctx context.Context, browser string) error {
		var err error
		_, _ = outputtest.Capture(t, func() (string, error) {
			err = work.draw(ctx, &output.Printer{}, Options{Browser: browser}, studio.NewRender(work.shots, nil))
			return "", nil
		})
		return err
	}

	// This test's own program refuses a browser's flags, so it exits at once.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := draw(t.Context(), exe); err == nil || !strings.Contains(err.Error(), "the browser left") {
		t.Errorf("a browser that exits early gave %v", err)
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if err := draw(stopped, "none"); !errors.Is(err, context.Canceled) {
		t.Errorf("an interrupted render gave %v", err)
	}
}
