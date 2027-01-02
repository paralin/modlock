package server

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/devmount"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/session/host"
	"github.com/paralin/modlock/session/mount"
	"github.com/paralin/modlock/source2/vconsole"
)

// hostServer runs the mods in modlock-host, with the game or without it.
type hostServer struct {
	*session.Session
	// log takes the host's console until it exits.
	log *os.File
}

// host starts a local server with the mods, writing its console to logPath.
// With --sandbox-host the server runs no game, so none launches or shows the
// mods' interfaces.
func (s *start) host(ctx context.Context, logPath string) (Server, error) {
	// Keep the server's console in a file; the mods' own lines arrive as
	// events.
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return nil, err
	}
	log, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}

	// Start the server, which launches the client once it is ready.
	running, err := s.session(ctx, log)
	if err != nil {
		_ = log.Close()
		return nil, err
	}
	s.describe(running, logPath)
	return &hostServer{running, log}, nil
}

// session starts the session with the mods' services and interfaces, writing
// the host's console to log.
func (s *start) session(ctx context.Context, log *os.File) (*session.Session, error) {
	// Serve the mods' interfaces unless they are off or no game shows them.
	var ui string
	var renderer *mount.Renderer
	if port := s.options.UIPort; port != 0 && !s.options.SandboxHost {
		var err error
		ui = "127.0.0.1:" + strconv.Itoa(int(port))
		if renderer, err = ReadRenderer(ctx); err != nil {
			s.out.Mark(output.Warning, "mod interfaces show only in the browser preview: "+err.Error())
		}
	}

	// Name who answers each service the mods call.
	services, err := s.services(filepath.Join(filepath.Dir(log.Name()), "fixtures.pb"))
	if err != nil {
		return nil, err
	}
	return session.Start(ctx, session.Config{
		Version:     s.out.Version,
		WithoutGame: s.options.SandboxHost,
		Host: host.Config{
			Mods:     s.mods,
			Port:     uint16(s.options.Port),
			Map:      s.mapName,
			GameMode: s.gameMode,
			Args:     s.options.Args,
			Settings: configPath("settings.json"),
			Files:    configPath("files"),
			Fixtures: services.fixtures,
			Output:   log,
		},
		Answer:    services.answer,
		Launch:    !s.options.NoGame,
		Interface: ui,
		Relay:     s.options.UIRelay,
		Renderer:  renderer,
		Preflight: s.warnForeignGameinfo,
		Events:    services.events,

		VConsole:      s.options.VConsole,
		VConsolePort:  int(s.options.VConsolePort),
		VConsoleReady: s.showVConsole,
	})
}

// warnForeignGameinfo warns when gameinfo.gi already has blocks or paths from
// other mod tools. Modlock leaves them in place and mounts its own block ahead
// of them. It runs once, before a game session mounts its package.
func (s *start) warnForeignGameinfo(gameDir string) {
	foreign := devmount.Foreign(gameDir)
	if len(foreign) == 0 {
		return
	}
	s.out.Mark(output.Warning, "gameinfo.gi also has entries from other mod tools ("+strings.Join(foreign, ", ")+"); Modlock puts its block ahead of them and leaves them in place")
}

// describe prints where the started session's parts are and how to join it.
func (s *start) describe(running *session.Session, logPath string) {
	// Without the game there is nothing to join.
	if running.WithoutGame {
		s.out.Sandbox("--sandbox-host asked for it")
		s.warnNoConsole()
	}
	s.out.Field("host", running.Executable)
	s.out.Field("console", logPath)
	if running.WithoutGame {
		return
	}

	// Steam cannot connect a game that is already running, so name the
	// console line that joins.
	s.out.Field("run", output.RunHint)
	s.out.Field("join", "connect 127.0.0.1:"+strconv.Itoa(int(s.options.Port))+" in a running game's console")
	if s.options.VConsole {
		s.out.Mark(output.Warning, "the game starts insecure for its console; restart it without --vconsole before you queue for a match")
	}
	s.out.Mark(output.Working, "starting the server")
}

// showVConsole reports the connection to the game's console, or why there is
// none.
func (s *start) showVConsole(console *vconsole.Session, err error) {
	if err != nil {
		s.out.Mark(output.Warning, "the game's console is off: "+err.Error())
		return
	}
	s.out.Mark(output.Live, "connected to the game's console at "+console.Client().Address())
}

// Host returns the session.
func (s *hostServer) Host() *session.Session { return s.Session }

// Wait waits for the host to exit, then closes its log.
func (s *hostServer) Wait() error {
	err := s.Session.Wait()
	_ = s.log.Close()
	return err
}

// Input sends in to the host as a console command from the first connected
// human, or from the stand-in player without a game, as a command typed in
// that player's game would arrive. The host reports a command no mod took as a
// CommandFailed event.
func (s *hostServer) Input(ctx context.Context, in *modcli.Input) string {
	// Only a command or a press travels as a console command.
	if in.GetChange() != nil || in.GetWindow() != nil {
		return "input changes and list rows reach the mods only with --sandbox"
	}
	line := commandLine(in)
	if line == "" {
		return ""
	}
	if err := s.Command(ctx, line); err != nil && ctx.Err() == nil {
		return err.Error()
	}
	return ""
}

// commandLine is the console command the player's game would send for in: a
// press as the game's button or layout script sends it, with a layout's
// payload in base64url, or a typed command, whose leading slash is optional
// as in chat. It is empty for an empty command and for input that no console
// command carries.
func commandLine(in *modcli.Input) string {
	// Send a typed command as it is, and a press without an action as one.
	press := in.GetPress()
	switch {
	case press == nil:
		return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(in.GetCommand()), "/"))
	case press.GetAction() == "":
		return "modlockpress " + press.GetMod() + " " + press.GetNode()
	}

	// Send an action with its payload in base64url.
	line := "modlockaction " + press.GetMod() + " " + press.GetNode() + " " + press.GetAction()
	if payload := press.GetPayload(); payload != "" {
		line += " " + base64.RawURLEncoding.EncodeToString([]byte(payload))
	}
	return line
}
