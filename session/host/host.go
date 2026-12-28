// Package host finds modlock-host, the game server's own program, and runs it
// with the mods: directly on Windows or without a game, and through Steam's
// Proton on Linux.
package host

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

// engineArgs keeps the server running its frames for the session. An
// empty server hibernates and runs no frames, so mods would wait for the first
// player. A joining player's last signon message spawns their hero, which on a
// cold host can take longer than the 200 ms burst the engine allows a client's
// messages before it drops them; a session serves only the players it
// invited, so allow a second.
const engineArgs = "+sv_hibernate_when_empty 0 +net_limit_sv_message_process_time_ms_drop_burst 1000"

// Host is a running modlock-host process.
type Host struct {
	// cmd is the host process, or Proton's wrapper around it.
	cmd *exec.Cmd
	// proton runs the Windows host on Linux, or is nil when the host runs
	// directly.
	proton *proton
	// control is the address the host dials, which no other running host has.
	control string
	// withoutGame is true for a host that runs no game, which ends itself
	// when interrupted.
	withoutGame bool
}

// Start starts the modlock-host at executable as config describes, dialing its
// controller at control. With game it is a listen server, which on Linux runs
// in a Proton prefix of its own, set up on first use. A nil game runs the mods
// without one, in a host built for this system. The host runs until Stop.
func Start(executable, control string, config Config, game *Game) (*Host, error) {
	// Choose how to run the host on this system.
	var through *proton
	switch {
	case game == nil || runtime.GOOS == "windows":
	case runtime.GOOS == "linux":
		found, err := findProton(game)
		if err != nil {
			return nil, err
		}
		if err := found.prepare(); err != nil {
			return nil, err
		}
		through = found
	default:
		return nil, errors.New("Deadlock servers run on Windows, or on Linux through Proton")
	}

	// Build the command, naming every path as the host sees it.
	var cmd *exec.Cmd
	if through != nil {
		cmd = through.command(executable, arguments(config, control, game, windowsPath)...)
	} else {
		cmd = exec.Command(executable, arguments(config, control, game, nativePath)...)
	}

	// Start the host in its own directory, where its libraries are.
	cmd.Dir = filepath.Dir(executable)
	if config.Output != nil {
		output := &consoleFilter{out: config.Output}
		cmd.Stdout, cmd.Stderr = output, output
	}
	cmd.WaitDelay = outputWait
	if err := cmd.Start(); err != nil {
		return nil, errors.Wrap(err, "start modlock-host")
	}
	return &Host{cmd: cmd, proton: through, control: control, withoutGame: game == nil}, nil
}

// arguments returns modlock-host's arguments for config, its controller's
// address and the game, naming each path through path, and leaving out each
// optional setting that is empty.
func arguments(config Config, control string, game *Game, path func(string) string) []string {
	// Name the game and its server's settings, or run without one.
	words := []string{"--no-game"}
	if game != nil {
		words = []string{
			"--game-dir", path(game.Dir),
			"--hostport", strconv.Itoa(int(config.Port)),
			"--engine-args", engineArgs,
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
		{"--control", control, false},
		{"--settings", config.Settings, true},
		{"--files", config.Files, true},
		{"--fixtures", config.Fixtures, true},
	}
	for _, option := range optional {
		switch {
		case option.value == "":
		case option.isPath:
			words = append(words, option.flag, path(option.value))
		default:
			words = append(words, option.flag, option.value)
		}
	}

	// Load each mod, then pass the mods' own arguments.
	for _, mod := range config.Mods {
		words = append(words, "--plugin", path(mod))
	}
	if len(config.Args) != 0 {
		words = append(append(words, "--"), config.Args...)
	}
	return words
}

// nativePath names a path as a host running natively sees it: unchanged.
func nativePath(path string) string {
	return path
}

// outputWait bounds how long Wait reads the output of a host that has exited.
// Under Proton, Wine processes that outlive the host can hold its output open
// without end.
const outputWait = 3 * time.Second

// Wait waits for the host to exit and for the rest of its output, which it
// stops reading after outputWait.
func (h *Host) Wait() error {
	err := h.cmd.Wait()
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	return err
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

// Stop ends the host and, under Proton, the processes that run it. Other
// sessions' hosts keep running.
func (h *Host) Stop() {
	// Under Proton the command is the runtime's container, which goes last.
	if h.proton != nil {
		h.proton.kill(h.control)
	}
	_ = h.cmd.Process.Kill()
}

// Find returns modlock-host.exe: MODLOCK_HOST when set, else the release
// matching version, downloaded once into the user cache.
func Find(ctx context.Context, version string) (string, error) {
	if path := os.Getenv("MODLOCK_HOST"); path != "" {
		return filepath.Abs(path)
	}
	return download(ctx, version)
}

// FindNative returns the modlock-host that runs on this system without a
// game: the one Find returns on Windows, and elsewhere the build
// MODLOCK_HOST names, since releases hold only the Windows host.
func FindNative(ctx context.Context, version string) (string, error) {
	path := os.Getenv("MODLOCK_HOST")
	switch {
	case runtime.GOOS == "windows":
		return Find(ctx, version)
	case path == "":
		return "", errors.New("releases have no modlock-host for this system; build one and set MODLOCK_HOST to it")
	case strings.EqualFold(filepath.Ext(path), ".exe"):
		return "", errors.Errorf("MODLOCK_HOST names the Windows host %s; set it to a modlock-host built for this system", path)
	}
	return filepath.Abs(path)
}
