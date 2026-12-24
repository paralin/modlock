package host

import (
	"io"

	"github.com/paralin/modlock/src/wasm"
)

// Config is how modlock-host runs the mods.
type Config struct {
	// Mods lists the built mods to load, as directories with mod.json.
	Mods []string
	// Port is the server's UDP port, unused without a game.
	Port uint16
	// Map is the map the server starts, or empty for the host's default.
	Map string
	// GameMode is the game mode the server loads its maps in.
	GameMode wasm.Manifest_GameMode
	// Args are passed to each mod's start handlers.
	Args []string
	// Settings is the file path for persistent player settings, or empty for
	// run-only settings.
	Settings string
	// Files is the directory for persistent mod file writes, or empty to
	// disallow writes.
	Files string
	// Fixtures is the file of service fixtures the host answers from, a
	// control.Fixtures message, or empty for none.
	Fixtures string
	// Output receives the host's console output.
	Output io.Writer
}

// DeadlockAppID is Deadlock's Steam application ID.
const DeadlockAppID = "1422450"

// Game is the installed game a host runs its server from.
type Game struct {
	// Dir is the Deadlock installation directory.
	Dir string
	// Steam is the Steam installation directory.
	Steam string
	// Libraries lists every Steam library directory. On Linux one holds the
	// Proton that runs the host.
	Libraries []string
}
