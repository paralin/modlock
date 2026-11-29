//go:build !windows

package session

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// TestSteamCommandReachesAPackagedClient launches a Flatpak installation
// through flatpak even when the root is the ~/.local/share/Steam link to it,
// because the installation's steam.sh would start a second client that ends
// the packaged client's session.
func TestSteamCommandReachesAPackagedClient(t *testing.T) {
	home := t.TempDir()
	flatpak := filepath.Join(home, ".var", "app", "com.valvesoftware.Steam", ".local", "share", "Steam")
	native := filepath.Join(home, ".steam", "steam")
	link := filepath.Join(home, ".local", "share", "Steam")
	for _, dir := range []string{flatpak, native, filepath.Dir(link)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(flatpak, link); err != nil {
		t.Fatal(err)
	}

	// found finds only the named programs, as on a PATH that holds them.
	found := func(names ...string) func(string) (string, error) {
		return func(name string) (string, error) {
			if slices.Contains(names, name) {
				return "/usr/bin/" + name, nil
			}
			return "", exec.ErrNotFound
		}
	}
	for _, c := range []struct {
		name   string
		root   string
		lookup func(string) (string, error)
		want   []string
	}{
		{"linked Flatpak", link, found("flatpak", "steam"), []string{"/usr/bin/flatpak", "run", "com.valvesoftware.Steam"}},
		{"Flatpak", flatpak, found("flatpak"), []string{"/usr/bin/flatpak", "run", "com.valvesoftware.Steam"}},
		{"Flatpak without flatpak", flatpak, found("steam"), []string{"/usr/bin/steam"}},
		{"native", native, found("flatpak", "steam"), []string{"/usr/bin/steam"}},
		{"native without steam", native, found(), []string{filepath.Join(native, "steam.sh")}},
	} {
		if got := steamCommandFor(c.root, c.lookup); !slices.Equal(got, c.want) {
			t.Errorf("%s: steamCommandFor = %q, want %q", c.name, got, c.want)
		}
	}
}
