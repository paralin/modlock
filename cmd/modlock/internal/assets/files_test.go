package assets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
)

// modlock runs an asset command with args as the command line does.
func modlock(t *testing.T, args ...string) error {
	out := &output.Printer{}
	app := &cli.App{Name: "modlock", Commands: []*cli.Command{
		LocalesCommand(), PanoramaCommand(out), VPKCommand(out), KV3Command(), TextureCommand(out),
	}}
	return app.RunContext(t.Context(), append([]string{"modlock"}, args...))
}

// printed runs an asset command that must work and returns what it printed.
func printed(t *testing.T, args ...string) string {
	t.Helper()
	text, _ := outputtest.Capture(t, func() (string, error) { return "", modlock(t, args...) })
	return text
}

// refused checks that the command fails and says want.
func refused(t *testing.T, want string, args ...string) {
	t.Helper()
	if err := modlock(t, args...); err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("modlock %v returned %v, want %q", args, err, want)
	}
}

// useProject moves the test into a new directory that holds files, away from
// any installed game.
func useProject(t *testing.T, files map[string]string) {
	t.Helper()
	t.Setenv("DEADLOCK_DIR", t.TempDir())
	t.Chdir(t.TempDir())
	for name, data := range files {
		if err := writeFile(filepath.FromSlash(name), []byte(data)); err != nil {
			t.Fatal(err)
		}
	}
}

// contents returns the file at name, which must exist.
func contents(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestReadInput takes one name, of a loose file or of one inside the archive
// --archive names.
func TestReadInput(t *testing.T) {
	useProject(t, map[string]string{"game/scripts/a.txt": "not a resource"})
	printed(t, "vpk", "pack", "game", "a.vpk")
	refused(t, "name one file", "kv3")
	refused(t, "name one file", "kv3", "a", "b")
	refused(t, "missing", "kv3", "missing")
	refused(t, "missing.vpk", "kv3", "--archive", "missing.vpk", "scripts/a.txt")
	refused(t, "scripts/b.txt", "kv3", "--archive", "a.vpk", "scripts/b.txt")
	refused(t, "truncated", "kv3", "--archive", "a.vpk", "scripts/a.txt")
}
