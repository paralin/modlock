package session

import (
	"io"

	"github.com/paralin/modlock/src/wasm"
)

// HostConfig describes one modlock-host run.
type HostConfig struct {
	// Executable is modlock-host.exe, beside its libraries.
	Executable string
	// WithoutGame runs the mods with no game, in a host built for this system.
	// GameDir, Port and Steam are unused then.
	WithoutGame bool
	// GameDir is the Deadlock installation directory.
	GameDir string
	// Mods lists the built mods to load, as directories with mod.json.
	Mods []string
	// Control is the address of the controller's Control link.
	Control string
	// Port is the server's UDP port.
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
	// Steam is the Steam installation; on Linux its Proton runs the host.
	Steam *Steam
	// Output receives the host's console output.
	Output io.Writer
}

// hostConfig returns the host run of the session config, with the host's
// executable, the game's directory, the control link's address and Steam.
func hostConfig(config Config, executable, gameDir, control string, steam *Steam) HostConfig {
	return HostConfig{
		Executable:  executable,
		WithoutGame: config.WithoutGame,
		GameDir:     gameDir,
		Mods:       config.Mods,
		Control:    control,
		Port:       config.Port,
		Map:        config.Map,
		GameMode:   config.GameMode,
		Args:       config.Args,
		Settings:   config.Settings,
		Files:      config.Files,
		Fixtures:   config.Fixtures,
		Steam:      steam,
		Output:     config.HostOutput,
	}
}
