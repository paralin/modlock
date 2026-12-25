// Package steamclient finds the Steam client installed on this computer and the
// command that hands it a request.
package steamclient

import (
	"os"
	"path/filepath"
)

// Find returns the first Steam installation directory that has a library, or
// empty when Steam is not installed.
func Find() string {
	for _, root := range roots() {
		if _, err := os.Stat(filepath.Join(root, "steamapps")); err == nil {
			return root
		}
	}
	return ""
}
