package steamclient

import (
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

// roots lists where Steam may be installed, the registered one first.
func roots() []string {
	usual := []string{`C:\Program Files (x86)\Steam`}
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam`, registry.QUERY_VALUE)
	if err != nil {
		return usual
	}
	defer key.Close()
	path, _, err := key.GetStringValue("SteamPath")
	if err != nil {
		return usual
	}
	return append([]string{filepath.Clean(path)}, usual...)
}

// Command returns the command that hands a request to the Steam client
// installed in root.
func Command(root string) []string {
	return []string{filepath.Join(root, "steam.exe")}
}
