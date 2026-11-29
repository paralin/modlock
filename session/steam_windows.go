package session

import (
	"path/filepath"

	"golang.org/x/sys/windows/registry"
)

// steamRoots lists where Steam may be installed, the registered one first.
func steamRoots() []string {
	roots := []string{`C:\Program Files (x86)\Steam`}
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam`, registry.QUERY_VALUE)
	if err != nil {
		return roots
	}
	defer key.Close()
	path, _, err := key.GetStringValue("SteamPath")
	if err != nil {
		return roots
	}
	return append([]string{filepath.Clean(path)}, roots...)
}

// steamCommand returns the command that hands a request to the Steam client
// installed in root.
func steamCommand(root string) []string {
	return []string{filepath.Join(root, "steam.exe")}
}
