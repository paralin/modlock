package account

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
)

// TestSigningInAndOut signs in only to a service that keeps the session
// private, and signs out whether or not there is a sign-in.
func TestSigningInAndOut(t *testing.T) {
	// Save a sign-in in an account of the test's own.
	config := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(name, config)
	}
	path, err := SessionFile()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := &output.Printer{}
	app := &cli.App{Name: "modlock", Commands: []*cli.Command{LoginCommand(out), LogoutCommand(out)}}

	// Refuse a service that would send the session in the clear.
	if err := app.RunContext(t.Context(), []string{"modlock", "login", "--origin", "http://example.com"}); err == nil {
		t.Error("signed in over plain http")
	}

	// Sign out twice.
	for range 2 {
		printed, _ := outputtest.Capture(t, func() (string, error) {
			return "", app.RunContext(t.Context(), []string{"modlock", "logout"})
		})
		if printed != "signed out\n" {
			t.Errorf("logout printed %q", printed)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("the sign-in is still there: %v", err)
		}
	}
}
