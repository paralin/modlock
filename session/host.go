package session

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// hostEngineArgs keeps the server running its frames for the session. An
// empty server hibernates and runs no frames, so mods would wait for the first
// player. A joining player's last signon message spawns their hero, which on a
// cold host can take longer than the 200 ms burst the engine allows a client's
// messages before it drops them; a session serves only the players it
// invited, so allow a second.
const hostEngineArgs = "+sv_hibernate_when_empty 0 +net_limit_sv_message_process_time_ms_drop_burst 1000"

// Host is a running modlock-host process.
type Host struct {
	// cmd is the host process, or Proton's wrapper around it.
	cmd *exec.Cmd
	// proton runs the Windows host on Linux, or is nil when the host runs
	// directly.
	proton *Proton
	// withoutGame is true for a host that runs no game, which ends itself
	// when interrupted.
	withoutGame bool
}

// StartHost starts modlock-host as a listen server with the mods. On Windows
// the host runs directly; on Linux it runs through Steam's Proton in a prefix
// of its own. A host without a game runs directly on every system.
func StartHost(ctx context.Context, config HostConfig) (*Host, error) {
	// Choose how to run the Windows host on this system.
	var proton *Proton
	switch {
	case config.WithoutGame || runtime.GOOS == "windows":
	case runtime.GOOS == "linux":
		found, err := FindProton(config.Steam)
		if err != nil {
			return nil, err
		}
		if err := found.Prepare(ctx); err != nil {
			return nil, err
		}
		proton = found
	default:
		return nil, errors.New("Deadlock servers run on Windows, or on Linux through Proton")
	}

	// Build the command, naming every path as the host sees it.
	var cmd *exec.Cmd
	if proton != nil {
		cmd = proton.Command(ctx, config.Executable, hostArguments(config, WindowsPath)...)
	} else {
		cmd = exec.CommandContext(ctx, config.Executable, hostArguments(config, nativePath)...)
	}

	// Start the host in its own directory, where its libraries are.
	cmd.Dir = filepath.Dir(config.Executable)
	if config.Output != nil {
		output := &consoleFilter{out: config.Output}
		cmd.Stdout, cmd.Stderr = output, output
	}
	if err := cmd.Start(); err != nil {
		return nil, errors.Wrap(err, "start modlock-host")
	}
	return &Host{cmd: cmd, proton: proton, withoutGame: config.WithoutGame}, nil
}

// hostArguments returns modlock-host's arguments for config, naming each path
// through path, and leaving out each optional setting that is empty.
func hostArguments(config HostConfig, path func(string) string) []string {
	// Name the game and its server's settings, or run without one.
	arguments := []string{"--no-game"}
	if !config.WithoutGame {
		arguments = []string{
			"--game-dir", path(config.GameDir),
			"--hostport", strconv.Itoa(int(config.Port)),
			"--engine-args", hostEngineArgs,
		}
	}

	// The host plays the standard match unless told another mode, which a host
	// older than game modes does not take.
	var gameMode string
	if config.GameMode != wasm.Manifest_GAME_MODE_NORMAL {
		gameMode = config.GameMode.String()
	}

	// Pass each optional setting that is set, naming paths as the host does.
	optional := []struct {
		flag, value string
		isPath      bool
	}{
		{"--map", config.Map, false},
		{"--game-mode", gameMode, false},
		{"--control", config.Control, false},
		{"--settings", config.Settings, true},
		{"--files", config.Files, true},
		{"--fixtures", config.Fixtures, true},
	}
	for _, option := range optional {
		switch {
		case option.value == "":
		case option.isPath:
			arguments = append(arguments, option.flag, path(option.value))
		default:
			arguments = append(arguments, option.flag, option.value)
		}
	}

	// Load each mod, then pass the mods' own arguments.
	for _, mod := range config.Mods {
		arguments = append(arguments, "--plugin", path(mod))
	}
	if len(config.Args) != 0 {
		arguments = append(append(arguments, "--"), config.Args...)
	}
	return arguments
}

// nativePath names a path as a host running natively sees it: unchanged.
func nativePath(path string) string {
	return path
}

// Wait waits for the host to exit.
func (h *Host) Wait() error {
	return h.cmd.Wait()
}

// interruptWait bounds how long an interrupted host has to stop its mods and
// send their last events.
const interruptWait = 3 * time.Second

// Interrupt asks a host without a game to stop its mods and exit, and reports
// whether it was asked; one still running after interruptWait is killed. A game
// server, and any host on Windows, takes no such request.
func (h *Host) Interrupt() bool {
	if !h.withoutGame || h.cmd.Process.Signal(syscall.SIGTERM) != nil {
		return false
	}
	time.AfterFunc(interruptWait, h.Stop)
	return true
}

// Stop ends the host and, under Proton, every process in its prefix.
func (h *Host) Stop() {
	if h.cmd.Process != nil {
		_ = h.cmd.Process.Kill()
	}
	if h.proton != nil {
		h.proton.Kill()
	}
}

// FindHost returns modlock-host.exe: MODLOCK_HOST when set, else the release
// matching version, downloaded once into the user cache.
func FindHost(ctx context.Context, version string) (string, error) {
	if path := os.Getenv("MODLOCK_HOST"); path != "" {
		return filepath.Abs(path)
	}
	return DownloadHost(ctx, version)
}

// FindNativeHost returns the modlock-host that runs on this system without a
// game: the one FindHost returns on Windows, and elsewhere the build
// MODLOCK_HOST names, since releases hold only the Windows host.
func FindNativeHost(ctx context.Context, version string) (string, error) {
	path := os.Getenv("MODLOCK_HOST")
	switch {
	case runtime.GOOS == "windows":
		return FindHost(ctx, version)
	case path == "":
		return "", errors.New("releases have no modlock-host for this system; build one and set MODLOCK_HOST to it")
	case strings.EqualFold(filepath.Ext(path), ".exe"):
		return "", errors.Errorf("MODLOCK_HOST names the Windows host %s; set it to a modlock-host built for this system", path)
	}
	return filepath.Abs(path)
}
