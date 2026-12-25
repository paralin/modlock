package project

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/sourcemap"
	"github.com/paralin/modlock/src/wasm"
	"github.com/paralin/modlock/src/wasm/scores"
	"github.com/paralin/modlock/src/wasm/settings"
	"github.com/pkg/errors"
)

// TestBuildRelease checks that a release bundles a script mod minified with
// Rolldown and a dev build bundles it readable with esbuild, both keeping the
// mod's code and turning a style sheet import into the call that adds it. The
// dev build's source map leads its lines back to the source; a release holds
// no map.
func TestBuildRelease(t *testing.T) {
	if testing.Short() {
		t.Skip("downloads Node and Rolldown")
	}
	ctx := context.Background()
	p, err := New(ctx, filepath.Join(t.TempDir(), "probe"), "", wasm.Manifest_LANGUAGE_TYPESCRIPT, "", io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	// Import a sheet from the content styles directory.
	styles := filepath.Join(p.Dir, ContentDir, "styles", "hud")
	if err := os.MkdirAll(styles, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(styles, "board.css"), []byte(".Board { color: red; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(p.Dir, p.scriptEntry())
	source, err := os.ReadFile(main)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(main, append([]byte("import './content/styles/hud/board.css'\n"), source...), 0o644); err != nil {
		t.Fatal(err)
	}

	built := map[Mode]string{}
	for _, mode := range []Mode{Dev, Release} {
		if err := p.Build(ctx, io.Discard, mode); err != nil {
			t.Fatalf("build mode %d: %v", mode, err)
		}
		script, err := os.ReadFile(filepath.Join(p.Output(), ScriptEntry))
		if err != nil {
			t.Fatal(err)
		}
		built[mode] = string(script)
		locateGreeting(t, p, main, string(script))
	}
	for mode, script := range built {
		if !strings.Contains(script, "Hello from Probe!") {
			t.Errorf("build mode %d lost the greeting", mode)
		}
		if !strings.Contains(script, "hud/board.css") {
			t.Errorf("build mode %d does not add the sheet", mode)
		}
	}
	layouts, _ := filepath.Glob(filepath.Join(p.Output(), "panorama", "layout", "*", "hud", "board.css.vxml_c"))
	if len(layouts) != 1 {
		t.Errorf("the build holds sheet layouts %v", layouts)
	}

	// A sheet outside the styles directory fails each build at its import.
	if err := os.WriteFile(filepath.Join(p.Dir, "board.css"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(main, append([]byte("import './board.css'\n"), source...), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []Mode{Dev, Release} {
		err := p.Build(ctx, io.Discard, mode)
		var check *CheckError
		if !errors.As(err, &check) || len(check.Diagnostics) == 0 ||
			!strings.Contains(check.Diagnostics[0].Message, "content/styles/") ||
			filepath.Base(check.Diagnostics[0].File) != p.scriptEntry() {
			t.Errorf("build mode %d of a sheet outside the styles directory: %v %v", mode, err, check.Diagnostics)
		}
	}
	if len(built[Release]) >= len(built[Dev])/2 {
		t.Errorf("release is %d bytes, dev %d: not minified", len(built[Release]), len(built[Dev]))
	}
	if strings.Count(built[Release], "\n") > 2 {
		t.Errorf("release has %d lines, want one", strings.Count(built[Release], "\n")+1)
	}
}

// locateGreeting checks that the dev build's source map leads the bundle's
// greeting back to its line in main.
func locateGreeting(t *testing.T, p *Project, main, script string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(p.Output(), SourceMapEntry))
	if err != nil {
		t.Fatal(err)
	}
	sources, err := sourcemap.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	const greeting = "Hello from Probe!"
	before, _, _ := strings.Cut(script, greeting)
	line := strings.Count(before, "\n") + 1
	column := len(before) - strings.LastIndex(before, "\n")
	at, ok := sources.Locate(line, column)
	source, _ := os.ReadFile(main)
	before, _, _ = strings.Cut(string(source), greeting)
	want := strings.Count(before, "\n") + 1

	// The bundler names the source by its real path, which differs from the
	// project's when a temporary directory sits behind a symbolic link.
	mapped, _ := filepath.EvalSymlinks(filepath.Join(p.Output(), filepath.FromSlash(at.Source)))
	real, _ := filepath.EvalSymlinks(main)
	if !ok || mapped != real || at.Line != want {
		t.Errorf("the greeting at bundle line %d maps to %+v %v, want %s:%d", line, at, ok, main, want)
	}
}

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
			writeFile(t, p.Dir, test.file, "not JSON")
		}
		writeFile(t, p.Output(), ScriptEntry, "previous")
		if err := p.Build(t.Context(), io.Discard, Dev); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: got %v, want %q", name, err, test.want)
		}
		if data, err := os.ReadFile(filepath.Join(p.Output(), ScriptEntry)); err != nil || string(data) != "previous" {
			t.Errorf("%s: the previous build is %q, %v", name, data, err)
		}
	}
}

// TestCheckError describes a failed check in its own line and unwraps to the
// failure.
func TestCheckError(t *testing.T) {
	err := error(&CheckError{Err: errors.Wrap(errTypes, "duel")})
	if err.Error() != "duel: the mod has type errors" || !errors.Is(err, errTypes) {
		t.Errorf("got %q, want the failure it wraps", err)
	}
}

// TestRun prints what a tool prints, and locates the problems of one that
// fails alone.
func TestRun(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs a shell")
	}
	p := &Project{Dir: t.TempDir()}
	for _, code := range []string{"0", "3"} {
		// The tool runs in the project and prints on both of its outputs.
		var output bytes.Buffer
		located := ""
		tool := exec.Command("sh", "-c", "touch ran; echo out; echo err >&2; exit "+code)
		problems, err := p.run(tool, &output, func(dir string, printed []byte) []*cli.Diagnostic {
			located = dir + ": " + string(printed)
			return []*cli.Diagnostic{{Line: 3}}
		})
		if _, missing := os.Stat(filepath.Join(p.Dir, "ran")); missing != nil || output.String() != "out\nerr\n" {
			t.Errorf("exit %s: printed %q, %v", code, output.String(), missing)
		}

		// Only the failure has problems.
		want, count := "", 0
		if code != "0" {
			want, count = p.Dir+": out\nerr\n", 1
		}
		if (err != nil) != (code != "0") || len(problems) != count || located != want {
			t.Errorf("exit %s: got %v, %v from %q; want %d problems from %q", code, problems, err, located, count, want)
		}
	}
}
