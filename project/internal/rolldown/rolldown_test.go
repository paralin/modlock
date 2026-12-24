package rolldown

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paralin/modlock/js"
	"github.com/pkg/errors"
)

// TestBundleError checks that a mod Rolldown cannot bundle fails with
// a located diagnostic.
func TestBundleError(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads Node and Rolldown")
	}
	ctx := context.Background()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.ts"), []byte("import { x } from './missing.js'\nconsole.log(x)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	library, err := js.Library(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = Bundle(ctx, Source{Dir: dir, Entry: "main.ts", Library: library}, io.Discard)
	var problems Problems
	if !errors.As(err, &problems) {
		t.Fatalf("got %v, want Problems", err)
	}
	if len(problems) == 0 || !strings.Contains(problems[0].Message, "missing") {
		t.Fatalf("problems %v do not name the missing import", problems)
	}
	if got := problems[0].File; got != filepath.Join(dir, "main.ts") {
		t.Errorf("problem in %q, want main.ts", got)
	}
}
