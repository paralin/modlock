package play

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/sandbox"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/source2/vconsole"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// RunHint tells a person how to reach a mod's console.
const RunHint = "start a line with > to run it in a Python mod, such as > modlock.players()"

// game is a running set of mods.
type game interface {
	// Reload replaces the running mod with the build at path.
	Reload(ctx context.Context, path string) error
	// Call calls a service a running mod serves; the answer arrives as an
	// event.
	Call(ctx context.Context, call *control.ModCall) error
	// Deliver passes the player's input to the mods, and returns why none took
	// it.
	Deliver(ctx context.Context, in *cli.Input) error
	// Share feeds the player's controllers and serves guests, until ctx ends.
	Share(ctx context.Context, share *sharing)
	// Wait waits for the game to end.
	Wait() error
	// Stop ends the game.
	Stop()
}

// mod is a built mod.
type mod struct {
	// dir is its directory.
	dir string
	// manifest is its mod.json.
	manifest *wasm.Manifest
}

// readMods reads the mods built in dirs.
func readMods(dirs []string) ([]mod, error) {
	mods := make([]mod, 0, len(dirs))
	for _, dir := range dirs {
		manifest, err := project.ReadManifest(dir)
		if err != nil {
			return nil, err
		}
		mods = append(mods, mod{dir: dir, manifest: manifest})
	}
	return mods, nil
}

// world returns the first map a mod names, and the first game mode a mod names
// other than the standard match.
func world(mods []mod) (string, wasm.Manifest_GameMode) {
	// The first mod that names one decides.
	var name string
	var mode wasm.Manifest_GameMode
	for _, each := range mods {
		if name == "" {
			name = each.manifest.GetMap()
		}
		if mode == wasm.Manifest_GAME_MODE_NORMAL {
			mode = each.manifest.GetGameMode()
		}
	}
	return name, mode
}

// startGame starts the mods built in dirs in a local server, or in the sandbox
// when this computer cannot run the game or the options ask for it.
func (r *run) startGame(ctx context.Context, dirs []string) (game, error) {
	// Read the mods.
	mods, err := readMods(dirs)
	if err != nil {
		return nil, err
	}
	r.frames = newLocator(mods)

	// Start a server where the game runs, or modlock-host without the game.
	if r.SandboxHost {
		return r.startServer(ctx, mods, dirs)
	}
	reason := "--sandbox asked for it"
	if !r.Sandbox {
		running, err := r.startServer(ctx, mods, dirs)
		if err == nil {
			return running, nil
		}
		if !errors.Is(err, session.ErrNoGame) {
			return nil, err
		}
		reason = err.Error()
	}

	// Run the mods in the sandbox.
	return r.startSandbox(ctx, mods, dirs, reason), nil
}

// startSandbox runs mods in the sandbox because of reason, with the
// interpreters from the host's package and the modules compiled in earlier
// sessions.
func (r *run) startSandbox(ctx context.Context, mods []mod, dirs []string, reason string) game {
	// Say so.
	r.send(report.Event(&cli.Event{Body: &cli.Event_Sandbox{Sandbox: &cli.Sandbox{Reason: reason}}}))
	if r.Forward != "" {
		r.send(report.Note(report.Warn, "the sandbox answers services from fixtures; --forward-services works only in the game"))
	}
	if r.VConsole {
		r.send(report.Note(report.Warn, "the sandbox has no game console; --vconsole works only in the game"))
	}

	// Start it.
	compiled := ""
	if cache, err := os.UserCacheDir(); err == nil {
		compiled = filepath.Join(cache, "modlock", "compiled")
	}
	name, _ := world(mods)
	return &sandboxed{sandbox.Start(ctx, sandbox.Config{
		Mods:     dirs,
		Map:      name,
		Args:     r.Args,
		Settings: configPath("settings.json"),
		Files:    configPath("files"),
		Compiled: compiled,
		Interpreters: func(ctx context.Context) (string, error) {
			host, err := session.FindHost(ctx, r.Version)
			return filepath.Dir(host), err
		},
		Events:   r.host,
		Fixtures: fixtureDir,
		Persist:  persistDir,
	})}
}

// Handle is a started set of mods managed by the caller rather than Run's
// watch loop. It shares startGame with Run.
type Handle struct {
	game
	// Sandbox is true when the mods run in the Go sandbox rather than a server.
	Sandbox bool
	// Address is the server's loopback address when running a server.
	Address string
}

// Start starts options.Mods in a local server or the sandbox and returns a
// Handle to reload, feed input to, wait for, and stop it.
func Start(ctx context.Context, options Options, send report.Func) (*Handle, error) {
	r := &run{Options: options, send: send}
	started, err := r.startGame(ctx, options.Mods)
	if err != nil {
		return nil, err
	}
	_, isSandbox := started.(*sandboxed)
	handle := &Handle{game: started, Sandbox: isSandbox}
	if !isSandbox && !options.SandboxHost {
		handle.Address = "127.0.0.1:" + strconv.Itoa(int(options.Port))
	}
	return handle, nil
}

// startServer starts a local server with mods.
func (r *run) startServer(ctx context.Context, mods []mod, dirs []string) (game, error) {
	// Keep the server's console in a file; the mods' own lines arrive as
	// events.
	path := r.LogFile
	if path == "" {
		var err error
		if path, err = r.logPath(); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	log, err := os.Create(path)
	if err != nil {
		return nil, err
	}

	// Start the server, which launches the client once it is ready.
	running, err := r.startSession(ctx, mods, dirs, log)
	if err != nil {
		_ = log.Close()
		return nil, err
	}

	// Steam cannot connect a game that is already running, so name the
	// console line that joins.
	r.send(report.Field("host", running.Executable))
	r.send(report.Field("console", path))
	r.send(report.Field("run", RunHint))
	r.send(report.Field("join", "connect "+loopback(int(r.Port))+" in a running game's console"))
	r.send(report.Note(report.Wait, "starting the server"))
	return &server{Session: running, log: log}, nil
}

// startSession starts the session of a server with mods whose console goes to
// log.
func (r *run) startSession(ctx context.Context, mods []mod, dirs []string, log *os.File) (*session.Session, error) {
	// Serve the mods' interfaces unless they are off or no game shows them.
	var address string
	var renderer *session.Renderer
	if r.Interface.Port != 0 && !r.SandboxHost {
		var err error
		address = loopback(int(r.Interface.Port))
		if renderer, err = readRenderer(ctx); err != nil {
			r.send(report.Note(report.Warn, "mod interfaces show only in the browser preview: "+err.Error()))
		}
	}

	// Decide who answers each service the mods call.
	answers, err := newServices(mods, r.Forward, r.SessionFile, r.send)
	if err != nil {
		return nil, err
	}
	fixtures, err := answers.write(filepath.Join(filepath.Dir(log.Name()), "fixtures.pb"))
	if err != nil {
		return nil, err
	}

	// Start it.
	name, mode := world(mods)
	return session.Start(ctx, session.Config{
		Version:     r.Version,
		WithoutGame: r.SandboxHost,
		Mods:        dirs,
		Port:        r.Port,
		Map:         name,
		GameMode:    mode,
		Args:        r.Args,
		Settings:    configPath("settings.json"),
		Files:       configPath("files"),
		Fixtures:    fixtures,
		Answer:      answers.answer,
		Launch:      !r.NoGame && !r.SandboxHost,
		VConsole:    r.VConsole && !r.SandboxHost,
		VConsolePort: r.VConsolePort,
		VConsoleReady: func(console *vconsole.Session, err error) {
			if err != nil {
				r.send(report.Note(report.Warn, "the game's console is off: "+err.Error()))
				return
			}
			r.send(report.Note(report.Good, "connected to the game's console at "+console.Client().Address()))
		},
		HostOutput: log,
		Interface:  address,
		Relay:      r.Interface.Relay,
		Renderer:   renderer,
		Events: func(event *control.HostEvent) {
			answers.follow(event)
			r.host(event)
		},
	})
}

// server is a game in a local Deadlock server.
type server struct {
	*session.Session
	// log is the file of the server's console, closed when the server ends.
	log *os.File
}

// Deliver sends in to the host as a console command from the first connected
// human. The host reports a command no mod took as a CommandFailed event.
func (s *server) Deliver(ctx context.Context, in *cli.Input) error {
	// Only a command or a press travels as a console command.
	if in.GetChange() != nil || in.GetWindow() != nil {
		return errors.New("input changes and list rows reach the mods only in the sandbox")
	}
	line := commandLine(in)
	if line == "" {
		return nil
	}
	return s.Command(ctx, line)
}

// Share hosts the server for guests when the options ask for it, and feeds the
// player's controllers while no daemon that hosts it does.
func (s *server) Share(ctx context.Context, share *sharing) {
	if share.feed != nil {
		share.host(ctx, s.Session)
	}
	share.feedLocal(ctx, s.Session)
}

// Wait waits for the server to end.
func (s *server) Wait() error {
	err := s.Session.Wait()
	_ = s.log.Close()
	return err
}

// sandboxed is a game in the sandbox, with a stand-in player.
type sandboxed struct {
	*sandbox.Sandbox
}

// Deliver passes in to the sandbox's mods as the stand-in player.
func (s *sandboxed) Deliver(ctx context.Context, in *cli.Input) error {
	// Send a command.
	press, change, window := in.GetPress(), in.GetChange(), in.GetWindow()
	if press == nil && change == nil && window == nil {
		command := strings.TrimSpace(in.GetCommand())
		handled, err := s.Command(ctx, command)
		if err == nil && !handled && command != "" {
			return errors.New("no mod handled " + command)
		}
		return err
	}

	// Pass what the player does in an interface to the mod that shows it. A
	// press the game would refuse says why.
	var slug, what string
	var taken bool
	var err error
	switch {
	case press != nil:
		slug, what = press.GetMod(), "press"
		taken, err = s.Press(ctx, slug, press.GetSlot(), press.GetNode(), press.GetAction(), press.GetPayload())
	case change != nil:
		slug, what = change.GetMod(), "change"
		taken, err = s.Input(ctx, slug, change.GetEvent())
	default:
		slug, what = window.GetMod(), "window"
		taken, err = s.Window(ctx, slug, window.GetEvent())
	}
	if err != nil {
		return errors.Wrap(err, slug)
	}
	if !taken {
		return errors.Errorf("%s is not running to receive the %s", slug, what)
	}
	return nil
}

// Share says that guests cannot join, when the options let them. The sandbox
// has no game connection to feed controllers to.
func (s *sandboxed) Share(_ context.Context, share *sharing) {
	if share.feed != nil {
		share.send(report.Note(report.Warn, "guests join only a game server, not the sandbox"))
	}
}
