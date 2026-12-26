package sandbox

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/paralin/modlock/src/wasm"
)

// TestReadBuildRefuses refuses a directory that holds no whole build, and says
// what is wrong with it.
func TestReadBuildRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		manifest string
		want     string
	}{
		"no manifest":       {"", "read mod.json"},
		"malformed":         {"{", "parse mod.json"},
		"slug that leaves":  {`{"slug": "../hud", "entry": "mod.wasm"}`, `the slug "../hud"`},
		"entry that leaves": {`{"slug": "hud", "entry": "../mod.wasm"}`, `mod.json entry "../mod.wasm" is not a file in the mod`},
		"no entry":          {`{"slug": "hud", "entry": "mod.wasm"}`, "read the entry"},
	} {
		t.Run(name, func(t *testing.T) {
			dist := fstest.MapFS{}
			if c.manifest != "" {
				dist[ManifestFile] = &fstest.MapFile{Data: []byte(c.manifest)}
			}
			if _, err := ReadBuild(dist); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("refused with %v, want %q", err, c.want)
			}
		})
	}
}

// TestReadBuildChecksTheSlug refuses a build whose slug would name a directory
// outside the one that keeps the mod's files, in the words check.Mod uses.
func TestReadBuildChecksTheSlug(t *testing.T) {
	for slug, want := range map[string]string{
		"hello":         "",
		"../../escaped": `mod.json: the slug "../../escaped" must be lowercase letters, digits and single hyphens`,
		"..":            `mod.json: the slug ".." must be lowercase letters, digits and single hyphens`,
		"":              `mod.json: the slug "" must be lowercase letters, digits and single hyphens`,
	} {
		_, err := ReadBuild(fstest.MapFS{
			ManifestFile: {Data: []byte(`{"slug": "` + slug + `", "entry": "main.js"}`)},
			"main.js":    {},
		})
		got := ""
		if err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("slug %q: got %q, want %q", slug, got, want)
		}
	}
}

// TestInterpreterMissing refuses a script mod when nothing here runs its
// language, and when the interpreters cannot be found or do not hold its own.
func TestInterpreterMissing(t *testing.T) {
	empty := t.TempDir()
	lost := errors.New("no host package")
	for name, c := range map[string]struct {
		runtime wasm.Manifest_Runtime
		dir     string
		err     error
		want    string
	}{
		"unknown runtime":  {wasm.Manifest_Runtime(99), empty, nil, "which this Modlock does not run"},
		"no interpreters":  {wasm.Manifest_RUNTIME_QUICKJS, "", lost, "find the interpreters: no host package"},
		"no Luau in them":  {wasm.Manifest_RUNTIME_LUAU, empty, nil, "read the interpreter"},
		"no Python either": {wasm.Manifest_RUNTIME_PYTHON, empty, nil, "python.wasm"},
	} {
		t.Run(name, func(t *testing.T) {
			s := &Sandbox{config: Config{Interpreters: func(context.Context) (string, error) { return c.dir, c.err }}}
			_, _, err := s.module(t.Context(), &Build{Manifest: &wasm.Manifest{Runtime: c.runtime}})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("refused with %v, want %q", err, c.want)
			}
		})
	}
}
