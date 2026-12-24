package server

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/sandbox"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/session/host"
)

// sandboxServer runs the mods without the game.
type sandboxServer struct{ *sandbox.Sandbox }

// sandbox runs the mods in the sandbox, for reason, with the interpreters from
// the host's package and the modules compiled in earlier sessions.
func (s *start) sandbox(ctx context.Context, reason string) Server {
	// Say what the sandbox leaves out.
	s.out.Sandbox(reason)
	if s.options.Forward != "" {
		s.out.Mark(output.Warning, "the sandbox answers services from fixtures; --forward-services works only in the game")
	}
	s.warnNoConsole()

	// Run the mods.
	compiled := ""
	if cache, err := os.UserCacheDir(); err == nil {
		compiled = filepath.Join(cache, "modlock", "compiled")
	}
	return sandboxServer{sandbox.Start(ctx, sandbox.Config{
		Mods:     s.mods,
		Map:      s.mapName,
		Args:     s.options.Args,
		Settings: configPath("settings.json"),
		Files:    configPath("files"),
		Compiled: compiled,
		Interpreters: func(ctx context.Context) (string, error) {
			executable, err := host.Find(ctx, s.out.Version)
			return filepath.Dir(executable), err
		},
		Events:   s.events,
		Fixtures: projectFixtures,
		Persist:  persistDir,
	})}
}

// warnNoConsole says that a session without the game opens no console.
func (s *start) warnNoConsole() {
	if s.options.VConsole {
		s.out.Mark(output.Warning, "the sandbox has no game console; --vconsole works only in the game")
	}
}

// Host returns nil, since no host runs.
func (s sandboxServer) Host() *session.Session { return nil }

// Input passes in to the mods as the stand-in player's.
func (s sandboxServer) Input(ctx context.Context, in *modcli.Input) string {
	switch {
	case in.GetPress() != nil:
		// A press the game would refuse says why.
		press := in.GetPress()
		pressed, err := s.Press(ctx, press.GetMod(), press.GetSlot(), press.GetNode(), press.GetAction(), press.GetPayload())
		if err != nil && ctx.Err() == nil {
			return press.GetMod() + ": " + err.Error()
		}
		if err == nil && !pressed {
			return press.GetMod() + " is not running to receive the press"
		}
	case in.GetChange() != nil:
		changed, err := s.Sandbox.Input(ctx, in.GetChange().GetMod(), in.GetChange().GetEvent())
		if err == nil && !changed {
			return in.GetChange().GetMod() + " is not running to receive the change"
		}
	case in.GetWindow() != nil:
		// A list's renderer asks for the rows it shows.
		asked, err := s.Window(ctx, in.GetWindow().GetMod(), in.GetWindow().GetEvent())
		if err == nil && !asked {
			return in.GetWindow().GetMod() + " is not running to receive the window"
		}
	default:
		command := strings.TrimSpace(in.GetCommand())
		handled, err := s.Command(ctx, command)
		if err == nil && !handled && command != "" {
			return "no mod handled " + command
		}
	}
	return ""
}
