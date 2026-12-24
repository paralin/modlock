// Package server runs mods on this computer, in a local Deadlock server or in
// the sandbox, as the command line's options ask.
package server

import (
	"context"
	"os"
	"path/filepath"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// Server is a running session: a local Deadlock server, or the sandbox.
type Server interface {
	// Reload replaces the running mod with the build at path.
	Reload(ctx context.Context, path string) error
	// Call calls a service a running mod serves; the answer arrives as a
	// called event.
	Call(ctx context.Context, call *control.ModCall) error
	// Input passes a player's input to the mods, and returns a line for the
	// creator when none took it, or empty.
	Input(ctx context.Context, in *modcli.Input) string
	// Host returns the session with the modlock-host the mods run in, or nil
	// in the sandbox.
	Host() *session.Session
	// Wait waits for the session to end. Call it once the server started,
	// since it also closes what the server writes to.
	Wait() error
	// Stop ends the session.
	Stop()
}

// start is what one session starts with.
type start struct {
	out     *output.Printer
	options Options
	// mods are the directories of the built mods.
	mods []string
	// mapName and gameMode are the first ones a mod names, other than the
	// standard match.
	mapName  string
	gameMode wasm.Manifest_GameMode
	// events takes the session's events.
	events func(*control.HostEvent)
}

// Start starts mods on the first map a mod names, in the first game mode a mod
// names other than the standard match: in a local server that writes its
// console to logPath, or in the sandbox when this computer cannot run the game
// or --sandbox asks for it. With --sandbox-host the server's own program runs
// them without the game instead.
func Start(ctx context.Context, out *output.Printer, options Options, mods []string, logPath string) (Server, error) {
	// Load the first map and the first game mode a mod names, and name the
	// source lines of the mods' slow frames.
	s := &start{out: out, options: options, mods: mods, events: locateFrames(mods, out.Host)}
	for _, mod := range mods {
		manifest, err := project.ReadManifest(mod)
		if err != nil {
			return nil, err
		}
		if s.mapName == "" {
			s.mapName = manifest.GetMap()
		}
		if s.gameMode == wasm.Manifest_GAME_MODE_NORMAL {
			s.gameMode = manifest.GetGameMode()
		}
	}

	// Start a server unless the sandbox was asked for or the game cannot run
	// here.
	if options.Sandbox && !options.SandboxHost {
		return s.sandbox(ctx, "--sandbox asked for it"), nil
	}
	running, err := s.host(ctx, logPath)
	switch {
	case err == nil:
		return running, nil
	case options.SandboxHost || !errors.Is(err, session.ErrNoGame):
		return nil, err
	}
	return s.sandbox(ctx, err.Error()), nil
}

// configPath returns the path to name inside Modlock's config directory (used
// for persistent player settings and mod files), or "" if the OS has no user
// config directory.
func configPath(name string) string {
	config, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(config, "modlock", name)
}
