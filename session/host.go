package session

import (
	"bytes"
	"context"
	"io"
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
	// control is the address the host dials, which no other running host has.
	control string
	// withoutGame is true for a host that runs no game, which ends itself
	// when interrupted.
	withoutGame bool
	// done is closed once cmd.Wait returns; waitErr holds its error.
	done    chan struct{}
	waitErr error
}

// StartHost starts modlock-host as a listen server with the mods. On Windows
// the host runs directly; on Linux it runs through Steam's Proton in a prefix
// of its own. A host without a game runs directly on every system. ctx bounds
// the start, which sets that prefix up the first time.
// The running host ends only by Stop or by itself: it has a process group of
// its own, so a Ctrl-C at the terminal, which reaches the whole group, does not
// end the server before Stop has released its players.
func StartHost(ctx context.Context, config HostConfig) (*Host, error) {
	// Choose how to run the host on this system.
	host := &Host{control: config.Control, withoutGame: config.WithoutGame, done: make(chan struct{})}
	switch {
	case config.WithoutGame || runtime.GOOS == "windows":
		host.cmd = exec.Command(config.Executable, hostArguments(config, nativePath)...)
	case runtime.GOOS == "linux":
		proton, err := FindProton(config.Steam)
		if err != nil {
			return nil, err
		}
		if err := proton.Prepare(ctx); err != nil {
			return nil, err
		}
		host.proton = proton
		host.cmd = proton.Command(context.WithoutCancel(ctx), config.Executable, hostArguments(config, WindowsPath)...)
	default:
		return nil, errors.New("Deadlock servers run on Windows, or on Linux through Proton")
	}

	// Start the host in its own directory, where its libraries are.
	host.cmd.Dir = filepath.Dir(config.Executable)
	if config.Output != nil {
		output := &consoleFilter{out: config.Output}
		host.cmd.Stdout, host.cmd.Stderr = output, output
	}
	if err := host.start(ctx); err != nil {
		return nil, err
	}
	go func() {
		host.waitErr = host.cmd.Wait()
		close(host.done)
	}()
	return host, nil
}

// start starts the host's command in a process group of its own, unless ctx
// has ended.
func (h *Host) start(ctx context.Context) error {
	if ctx.Err() != nil {
		return context.Canceled
	}
	h.cmd.SysProcAttr = ownGroup()
	return errors.Wrap(h.cmd.Start(), "start modlock-host")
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
	if h.done != nil {
		<-h.done
		return h.waitErr
	}
	return h.cmd.Wait()
}

// interruptWait bounds how long an interrupted host has to stop its mods and
// send their last events before Stop kills it.
const interruptWait = 3 * time.Second

// Interrupt asks a host without a game to stop its mods and exit, waits up to
// interruptWait for it to exit, kills it if it is still running, and returns
// only once the host has exited. A game server, and any host on Windows, takes
// no such request and returns false.
func (h *Host) Interrupt() bool {
	if h == nil || !h.withoutGame || h.cmd == nil || h.cmd.Process == nil {
		return false
	}
	if h.cmd.Process.Signal(syscall.SIGTERM) != nil {
		return false
	}
	if h.done != nil {
		select {
		case <-h.done:
		case <-time.After(interruptWait):
			h.Stop()
			<-h.done
		}
	}
	return true
}

// Stop ends the host with every process it started and, under Proton, the
// processes that run it. Other sessions' hosts keep running.
func (h *Host) Stop() {
	if h == nil || h.cmd == nil || h.cmd.Process == nil {
		return
	}
	killGroup(h.cmd.Process)
	if h.proton != nil {
		h.proton.KillHost(h.control)
	}
	if h.done != nil {
		<-h.done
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

// consoleNoise starts the line the server's text console writes on every
// frame when its standard input is not a console, as under a controller.
var consoleNoise = []byte("CTextConsoleWin::GetLine:")

// consoleFilter passes the host's console output on without its per-frame
// console noise. It holds a partial line until the line ends.
type consoleFilter struct {
	// out receives the kept lines.
	out io.Writer
	// partial holds the start of a line that has not ended yet.
	partial []byte
}

// Write passes on each complete line of data that is not console noise.
func (f *consoleFilter) Write(data []byte) (int, error) {
	f.partial = append(f.partial, data...)
	for {
		end := bytes.IndexByte(f.partial, '\n')
		if end < 0 {
			return len(data), nil
		}
		line := f.partial[:end+1]
		f.partial = f.partial[end+1:]
		if bytes.HasPrefix(line, consoleNoise) {
			continue
		}
		if _, err := f.out.Write(line); err != nil {
			return len(data), err
		}
	}
}
