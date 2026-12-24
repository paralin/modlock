//go:build !windows

package session

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// steamRoots lists where Steam may be installed: the native locations, then
// the private homes of the Flatpak and Snap packages, then macOS's.
func steamRoots() []string {
	home, _ := os.UserHomeDir()
	return []string{
		filepath.Join(home, ".local", "share", "Steam"),
		filepath.Join(home, ".steam", "steam"),
		filepath.Join(home, ".var", "app", "com.valvesoftware.Steam", ".local", "share", "Steam"),
		filepath.Join(home, "snap", "steam", "common", ".local", "share", "Steam"),
		filepath.Join(home, "Library", "Application Support", "Steam"),
	}
}

// packagedSteam is a Steam package that keeps its client in a sandbox: the
// directory its installation lives under, and the command that reaches the
// client inside.
type packagedSteam struct {
	dir     string
	command []string
}

// packagedSteams lists the Flatpak and Snap packages of Steam.
var packagedSteams = []packagedSteam{
	{"/.var/app/com.valvesoftware.Steam/", []string{"flatpak", "run", "com.valvesoftware.Steam"}},
	{"/snap/steam/", []string{"snap", "run", "steam"}},
}

// steamCommand returns the command that hands a request to the Steam client
// installed in root.
func steamCommand(root string) []string {
	return steamCommandFor(root, exec.LookPath)
}

// steamCommandFor returns steamCommand's result, finding programs with
// lookPath. An installation inside a package, even through a link such as
// ~/.local/share/Steam, is reached through the package: its steam.sh run
// outside the sandbox starts a second client, which signs the account in
// again and so ends the packaged client's session, and which lacks the
// libraries the sandbox provides. Otherwise steam on the PATH is the client,
// and the installation's own steam.sh is the last resort.
func steamCommandFor(root string, lookPath func(string) (string, error)) []string {
	// Resolve symlinks and launch through the package wrapper when Steam is packaged.
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		resolved = root
	}
	dir := filepath.ToSlash(resolved) + "/"
	for _, packaged := range packagedSteams {
		if !strings.Contains(dir, packaged.dir) {
			continue
		}
		if tool, err := lookPath(packaged.command[0]); err == nil {
			return append([]string{tool}, packaged.command[1:]...)
		}
	}
	if path, err := lookPath("steam"); err == nil {
		return []string{path}
	}
	return []string{filepath.Join(root, "steam.sh")}
}
