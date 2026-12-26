package project

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/scores"
	"github.com/paralin/modlock/src/wasm/settings"
	"github.com/pkg/errors"
)

// TestBuildRefuses fails a build on each declaration a check refuses and on a
// language it cannot build, before any compiler runs, and keeps the previous
// built mod.
func TestBuildRefuses(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*wasm.Manifest)
		file   string
		want   string
	}{
		"language": {func(*wasm.Manifest) {}, "", "cannot build LANGUAGE_UNKNOWN mods"},
		"setting":  {func(m *wasm.Manifest) { m.Settings = []*settings.Setting{{Key: "2d"}} }, "", `setting "2d"`},
		"board":    {func(m *wasm.Manifest) { m.Boards = []*scores.Board{{Name: "2d"}} }, "", `board "2d"`},
		"locales":  {func(*wasm.Manifest) {}, "locales/en.json", "locales/en.json"},
		"content":  {func(*wasm.Manifest) {}, "content/notes.txt", "content/notes.txt"},
	} {
		p := &Project{Dir: t.TempDir(), Manifest: &wasm.Manifest{Slug: "duel", Version: "1.0.0"}}
		test.change(p.Manifest)
		if test.file != "" {
			writeTest(t, p.Dir, test.file, "not JSON")
		}
		writeTest(t, p.Output(), ScriptEntry, "previous")
		if err := p.Build(t.Context(), io.Discard, Dev); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: got %v, want %q", name, err, test.want)
		}
		if data, err := os.ReadFile(filepath.Join(p.Output(), ScriptEntry)); err != nil || string(data) != "previous" {
			t.Errorf("%s: the previous build is %q, %v", name, data, err)
		}
	}
}

// TestCheckError reports the failure it wraps and unwraps to it.
func TestCheckError(t *testing.T) {
	cause := errors.New("the mod has type errors")
	err := error(&CheckError{Err: errors.Wrap(cause, "duel")})
	if err.Error() != "duel: the mod has type errors" || !errors.Is(err, cause) {
		t.Errorf("got %q, want the failure it wraps", err)
	}
}

