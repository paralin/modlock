package release

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/src/wasm"
)

// TestCheckRuntime checks that publish refuses a RUNTIME_WASM mod built for
// QuickJS unless the fallback is allowed, and passes every other build.
func TestCheckRuntime(t *testing.T) {
	wasmRuntime, quickjs := wasm.Manifest_RUNTIME_WASM, wasm.Manifest_RUNTIME_QUICKJS
	cases := []struct {
		name          string
		asked, built  wasm.Manifest_Runtime
		allowFallback bool
		refused       bool
	}{
		{"compiled", wasmRuntime, wasmRuntime, false, false},
		{"fell back", wasmRuntime, quickjs, false, true},
		{"fell back, allowed", wasmRuntime, quickjs, true, false},
		{"asks for QuickJS", quickjs, quickjs, false, false},
		{"asks for nothing", wasm.Manifest_RUNTIME_UNKNOWN, quickjs, false, false},
	}
	for _, c := range cases {
		err := checkRuntime(c.asked, c.built, c.allowFallback)
		if (err != nil) != c.refused {
			t.Errorf("%s: checkRuntime returned %v, want refused %v", c.name, err, c.refused)
		}
	}
}

// TestRunChecksOptionsFirst refuses a place that does not exist, or a
// prerelease anywhere but the service, before it builds anything.
func TestRunChecksOptionsFirst(t *testing.T) {
	// Name a project whose build would fail if it started.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, project.ManifestFile), []byte(`{"slug":"demo","version":"1.0.0","language":"LANGUAGE_GO"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	opened, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}

	// Each refusal comes with no report of a build.
	for want, options := range map[string]Options{
		`--to names "nowhere"`:                     {To: "nowhere"},
		"--prerelease publishes to hyperline only": {To: ToArchive, Prerelease: true},
	} {
		options.Project, options.Output = opened, io.Discard
		_, err := Run(t.Context(), options, func(report.Report) { t.Errorf("%s: something started before the refusal", want) })
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("got %v, want %q", err, want)
		}
	}
}
