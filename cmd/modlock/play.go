package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/boards"
	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/account"
	"github.com/paralin/modlock/cmd/modlock/internal/build"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/js"
	"github.com/paralin/modlock/persist"
	"github.com/paralin/modlock/project"
	modpublish "github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/sandbox"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/session/host"
	"github.com/paralin/modlock/session/mount"
	"github.com/paralin/modlock/source2/vconsole"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// sessionFlags configure the server and client of a session.
var sessionFlags = append([]cli.Flag{
	&cli.UintFlag{Name: "port", Value: session.DefaultPort, Usage: "the server's UDP port"},
	&cli.BoolFlag{Name: "no-game", Usage: "run only the server; join it yourself"},
	&cli.BoolFlag{
		Name:  "sandbox",
		Usage: "run the mods without the game, with a stand-in player, even where the game runs",
	},
	&cli.BoolFlag{
		Name:  "sandbox-host",
		Usage: "like --sandbox, but in modlock-host, the game server's own program, which MODLOCK_HOST names",
	},
	&cli.BoolFlag{
		Name:  "vconsole",
		Usage: "open the game's developer console to Modlock; the game starts insecure and cannot join matchmaking until you restart it",
	},
	&cli.UintFlag{Name: "vconsole-port", Usage: "the game's developer console `PORT` with --vconsole, or 0 for a free one"},
}, interfaceFlags...)

// interfaceFlags configure how the game shows the mods' interfaces.
var interfaceFlags = []cli.Flag{
	&cli.UintFlag{
		Name:  "ui-port",
		Value: session.DefaultInterfacePort,
		Usage: "the loopback port the game reads the mods' interfaces from; 0 turns them off",
	},
	&cli.StringFlag{
		Name:  "ui-relay",
		Value: session.DefaultRelay,
		Usage: "the origin of the https page the game reads the mods' interfaces through",
	},
}

// playCommand runs built mods locally and watches source projects by default,
// optionally serving the session to friends.
func playCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:  "play",
		Usage: "play mods locally or let friends join this PC's server",
		Description: "Play built mods or watch one source project, rebuilding on each save. " +
			"--watch=false uses existing builds, building projects with missing output. " +
			"Without the game, use the sandbox. Words after -- go to the mods' onStart handlers.\n\n" +
			"Examples:\n  modlock play\n  modlock play --lobby\n  modlock play --watch=false\n  modlock play --host\n  modlock play -- probe",
		ArgsUsage: "[MOD...] [-- ARG...]",
		Flags: append(slices.Clone(sessionFlags),
			build.ReleaseFlag,
			&cli.BoolFlag{Name: "watch", Value: true, Usage: "build one mod project and reload it on each save; --watch=false uses existing builds"},
			&cli.BoolFlag{Name: "host", Usage: "let friends join this PC's server with a join code"},
			&cli.BoolFlag{Name: "lobby", Usage: "let friends join this PC's server through a Hyperline lobby"},
			&cli.UintFlag{Name: "preview-port", Value: previewPort, Usage: "the watched project's browser preview port; 0 turns it off"},
			&cli.StringFlag{
				Name:  "forward-services",
				Usage: "answer the services the mods name from the service at this origin, as your saved modlock login, in place of fixtures",
			},
		),
		Action: func(c *cli.Context) error {
			// Take each mod as a built mod or a project's build, building a
			// project that has none yet, or every project with --release.
			paths := c.Args().Slice()
			if len(paths) == 0 {
				paths = []string{"."}
			}
			mods := make([]string, 0, len(paths))
			for _, path := range paths {
				dir, err := filepath.Abs(path)
				if err != nil {
					return err
				}
				opened, err := project.Open(dir)
				if err == nil {
					// Watch source projects, while built mods run directly.
					if c.Bool("watch") {
						if len(paths) > 1 {
							return errors.New("watching takes one mod project; pass --watch=false to play several mods")
						}
						return runDev(c, out, "play")
					}
					dir = opened.Output()
				}
				if len(mods) == 0 {
					out.Header("play", strings.Join(paths, " "))
				}
				_, err = os.Stat(filepath.Join(dir, project.ManifestFile))
				if err != nil && opened == nil {
					return errors.Errorf("%s is neither a mod project nor a built mod", path)
				}
				// --release rebuilds a project, so an earlier dev build
				// never stands in for the release.
				if opened != nil && (err != nil || c.Bool("release")) {
					if err := build.Project(c.Context, out, opened, build.Mode(c)); err != nil {
						return err
					}
				}
				mods = append(mods, dir)
			}

			// Capture guest interfaces before starting the server.
			feed := observeHosting(c, out)
			feedControllers := observeControllers(c, out, feed)

			// Run the session until the server stops.
			options, err := readSessionOptions(c)
			if err != nil {
				return err
			}
			cache, err := os.UserCacheDir()
			if err != nil {
				return err
			}
			running, err := startSession(c.Context, out, options, mods, filepath.Join(cache, "modlock", "server.log"))
			if err != nil {
				return err
			}
			defer running.Stop()
			feedControllers(running)
			if feed != nil {
				go hostSession(c, out, running, feed, mods)
			}
			return waitSession(c, out, running)
		},
	}
}

// server is a running session: a local Deadlock server, or the sandbox.
type server interface {
	// Reload replaces the running mod with the build at path.
	Reload(ctx context.Context, path string) error
	// Call calls a service a running mod serves; the answer arrives as a
	// called event.
	Call(ctx context.Context, call *control.ModCall) error
	// Wait waits for the session to end.
	Wait() error
	// Stop ends the session.
	Stop()
}

// sessionOptions configure a session: what sessionFlags choose, and the words
// for the mods.
type sessionOptions struct {
	// port is the server's UDP port.
	port uint
	// noGame runs only the server, and sandbox runs neither.
	noGame, sandbox bool
	// sandboxHost runs the mods without the game in modlock-host.
	sandboxHost bool
	// vconsole opens the launched game's console, on vconsolePort or on a free
	// port when that is zero.
	vconsole     bool
	vconsolePort uint
	// uiPort is the loopback port that serves the mods' interfaces, or zero to
	// serve none, and uiRelay the origin of the page the game reads them
	// through.
	uiPort  uint
	uiRelay string
	// forward is the origin that answers the mods' services, or empty.
	forward string
	// args are passed to the mods' start handlers.
	args []string
}

// readSessionOptions reads a command's sessionFlags.
func readSessionOptions(c *cli.Context) (sessionOptions, error) {
	options := sessionOptions{
		port:         c.Uint("port"),
		noGame:       c.Bool("no-game"),
		sandbox:      c.Bool("sandbox"),
		sandboxHost:  c.Bool("sandbox-host"),
		vconsole:     c.Bool("vconsole"),
		vconsolePort: c.Uint("vconsole-port"),
		uiPort:       c.Uint("ui-port"),
		uiRelay:      c.String("ui-relay"),
		forward:      c.String("forward-services"),
		args:         startArgs(c.Context),
	}

	// Refuse a console with no launched game to open it.
	switch {
	case options.vconsolePort > 65535:
		return options, errors.New("--vconsole-port takes a port up to 65535")
	case !options.vconsole && options.vconsolePort != 0:
		return options, errors.New("--vconsole-port needs --vconsole")
	case options.vconsole && options.noGame:
		return options, errors.New("--vconsole opens the console of the game modlock launches, so it does not go with --no-game")
	}
	return options, nil
}

// startSession starts mods on the first map a mod names, in the first game
// mode a mod names other than the standard match: in a local server that
// writes its console to logPath, or in the sandbox when this computer cannot
// run the game or --sandbox asks for it. With --sandbox-host the server's own
// program runs them without the game instead.
func startSession(ctx context.Context, out *output.Printer, options sessionOptions, mods []string, logPath string) (server, error) {
	// Load the first map and the first game mode a mod names.
	var mapName string
	var gameMode wasm.Manifest_GameMode
	for _, mod := range mods {
		manifest, err := project.ReadManifest(mod)
		if err != nil {
			return nil, err
		}
		if mapName == "" {
			mapName = manifest.GetMap()
		}
		if gameMode == wasm.Manifest_GAME_MODE_NORMAL {
			gameMode = manifest.GetGameMode()
		}
	}

	// Start a server unless the game cannot run here, naming the source
	// lines of the mods' slow frames.
	events := locateFrames(mods, out.Host)
	if options.sandboxHost {
		running, err := startServer(ctx, out, options, events, mods, mapName, gameMode, logPath)
		if err != nil {
			return nil, err
		}
		return running, nil
	}
	reason := "--sandbox asked for it"
	if !options.sandbox {
		running, err := startServer(ctx, out, options, events, mods, mapName, gameMode, logPath)
		if err == nil {
			return running, nil
		}
		if !errors.Is(err, session.ErrNoGame) {
			return nil, err
		}
		reason = err.Error()
	}

	// Run the mods in the sandbox, with the interpreters from the host's
	// package and the modules compiled in earlier sessions.
	out.Sandbox(reason)
	if options.forward != "" {
		out.Mark(output.Warning, "the sandbox answers services from fixtures; --forward-services works only in the game")
	}
	if options.vconsole {
		out.Mark(output.Warning, "the sandbox has no game console; --vconsole works only in the game")
	}
	compiled := ""
	if cache, err := os.UserCacheDir(); err == nil {
		compiled = filepath.Join(cache, "modlock", "compiled")
	}
	return sandbox.Start(ctx, sandbox.Config{
		Mods:     mods,
		Map:      mapName,
		Args:     options.args,
		Settings: configPath("settings.json"),
		Files:    configPath("files"),
		Compiled: compiled,
		Interpreters: func(ctx context.Context) (string, error) {
			executable, err := host.Find(ctx, Version)
			return filepath.Dir(executable), err
		},
		Events:   events,
		Fixtures: projectFixtures,
		Persist:  persistDir,
	}), nil
}

// showVConsole returns the report of the connection to the game's console.
func showVConsole(out *output.Printer) func(*vconsole.Session, error) {
	return func(console *vconsole.Session, err error) {
		if err != nil {
			out.Mark(output.Warning, "the game's console is off: "+err.Error())
			return
		}
		out.Mark(output.Live, "connected to the game's console at "+console.Client().Address())
	}
}

// projectFixtures is the service fixture directory of the project whose build
// is at path, or empty for a built mod outside a project.
func projectFixtures(path string) string {
	// A project's build sits in its build directory.
	if filepath.Base(path) != project.BuildDir {
		return ""
	}
	dir := filepath.Dir(path)
	if _, err := os.Stat(filepath.Join(dir, project.ManifestFile)); err != nil {
		return ""
	}
	return filepath.Join(dir, sandbox.FixtureDir)
}

// startServer starts a local server with mods on mapName in gameMode, writing
// its console to logPath and passing the host's events to events. With
// --sandbox-host the server runs no game, so none launches or shows the mods'
// interfaces.
func startServer(ctx context.Context, out *output.Printer, options sessionOptions, events func(*control.HostEvent), mods []string, mapName string, gameMode wasm.Manifest_GameMode, logPath string) (*session.Session, error) {
	// Keep the server's console in a file; the mods' own lines arrive as
	// events.
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return nil, err
	}
	log, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	context.AfterFunc(ctx, func() { _ = log.Close() })

	// Serve the mods' interfaces unless they are off or no game shows them.
	withoutGame := options.sandboxHost
	var ui string
	var renderer *mount.Renderer
	if port := options.uiPort; port != 0 && !withoutGame {
		ui = "127.0.0.1:" + strconv.Itoa(int(port))
		renderer, err = readRenderer(ctx)
		if err != nil {
			out.Mark(output.Warning, "mod interfaces show only in the browser preview: "+err.Error())
		}
	}

	// Answer persist here from the projects' files, whatever else is
	// forwarded, and rank scores on the mods' boards here unless the session
	// forwards services.
	forward := strings.TrimSuffix(options.forward, "/")
	records, err := newLocalPersist(out, mods)
	if err != nil {
		return nil, err
	}
	scores, err := newLocalScores(out, mods, forward)
	if err != nil {
		return nil, err
	}

	// Hand the host the projects' service fixtures, or the services to
	// forward, naming who answers each service the mods call.
	fixtures, err := writeFixtures(out, mods, filepath.Join(filepath.Dir(logPath), "fixtures.pb"), forward, records, scores)
	if err != nil {
		return nil, err
	}
	answer, err := forwarder(forward)
	if err != nil {
		return nil, err
	}
	answer = records.answer(scores.answer(answer))
	events = records.follow(scores.follow(events))

	// Start the server, which launches the client once it is ready.
	running, err := session.Start(ctx, session.Config{
		Version:     Version,
		WithoutGame: withoutGame,
		Host: host.Config{
			Mods:     mods,
			Port:     uint16(options.port),
			Map:      mapName,
			GameMode: gameMode,
			Args:     options.args,
			Settings: configPath("settings.json"),
			Files:    configPath("files"),
			Fixtures: fixtures,
			Output:   log,
		},
		Answer:    answer,
		Launch:    !options.noGame,
		Interface: ui,
		Relay:     options.uiRelay,
		Renderer:  renderer,
		Events:    events,

		VConsole:      options.vconsole,
		VConsolePort:  int(options.vconsolePort),
		VConsoleReady: showVConsole(out),
	})
	if err != nil {
		return nil, err
	}
	if withoutGame {
		out.Sandbox("--sandbox-host asked for it")
		if options.vconsole {
			out.Mark(output.Warning, "the sandbox has no game console; --vconsole works only in the game")
		}
		out.Field("host", running.Executable)
		out.Field("console", logPath)
		return running, nil
	}

	// Steam cannot connect a game that is already running, so name the
	// console line that joins.
	out.Field("host", running.Executable)
	out.Field("console", logPath)
	out.Field("run", output.RunHint)
	out.Field("join", "connect 127.0.0.1:"+strconv.Itoa(int(options.port))+" in a running game's console")
	if options.vconsole {
		out.Mark(output.Warning, "the game starts insecure for its console; restart it without --vconsole before you queue for a match")
	}
	out.Mark(output.Working, "starting the server")
	return running, nil
}

// writeFixtures writes the service fixtures of the projects whose builds are
// mods to path, as the host's --fixtures file, and prints which answers each
// service a mod names: a fixture, the local persist store or nobody. A mod
// that declares boards has its scores calls forwarded to this computer,
// where scores ranks them. It returns path, or empty when no mod has a
// fixture. The host refuses to start a mod whose needed service nobody
// provides.
func writeFixtures(out *output.Printer, mods []string, path, forward string, records *localPersist, scores *localScores) (string, error) {
	// Read each named service's fixture from its mod's project, or forward
	// every service to the origin forward names.
	fixtures := &control.Fixtures{}
	for _, mod := range mods {
		manifest, err := project.ReadManifest(mod)
		if err != nil {
			return "", err
		}
		slug := manifest.GetSlug()
		if scores.declares(slug) {
			fixtures.Forwards = append(fixtures.Forwards, &control.Forward{Mod: slug, Service: boards.Service, Target: "this computer"})
		}
		for _, service := range manifest.GetServices() {
			name := service.GetName()
			if name == persist.Service && records.declares(slug) {
				fixtures.Forwards = append(fixtures.Forwards, &control.Forward{Mod: slug, Service: name, Target: "this computer"})
				continue
			}
			if name == boards.Service && scores.declares(slug) {
				continue
			}
			if forward != "" {
				out.Mark(output.Detail, slug+": service "+name+": forwarded to "+forward)
				fixtures.Forwards = append(fixtures.Forwards, &control.Forward{Mod: slug, Service: name, Target: forward})
				continue
			}
			source, replies, err := sandbox.ReadFixture(projectFixtures(mod), name)
			switch {
			case err != nil:
				return "", err
			case source != "":
				out.Mark(output.Detail, slug+": service "+name+": fixture "+source)
			case service.GetOptional():
				out.Mark(output.Detail, slug+": service "+name+": nobody (optional)")
			default:
				out.Mark(output.Warning, slug+": service "+name+": nobody; the mod needs it, so add "+
					filepath.Join(sandbox.FixtureDir, name+".json"))
			}

			// Keep the replies in method order, so the file is the same each run.
			for _, method := range slices.Sorted(maps.Keys(replies)) {
				fixtures.Fixtures = append(fixtures.Fixtures, &control.Fixture{
					Mod: slug, Service: name, Method: method, Payload: replies[method], Source: source,
				})
			}
		}
	}

	// Write the file the host reads, or none.
	if len(fixtures.GetFixtures()) == 0 && len(fixtures.GetForwards()) == 0 {
		return "", nil
	}
	data, err := fixtures.MarshalVT()
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", errors.Wrap(err, "write the service fixtures")
	}
	return path, nil
}

// forwarder returns a handler that forwards service calls to origin using the
// saved modlock login (re-read per call), or nil if origin is empty.
func forwarder(origin string) (func(context.Context, *control.ServiceCall) ([]byte, error), error) {
	// Forward only when asked, to a service that keeps the session private.
	if origin == "" {
		return nil, nil
	}
	if err := modpublish.CheckOrigin(origin); err != nil {
		return nil, errors.Wrap(err, "--forward-services")
	}
	sessionFile, err := account.SessionFile()
	if err != nil {
		return nil, err
	}
	service := &modpublish.Hyperline{Origin: origin, SessionFile: sessionFile}
	return func(ctx context.Context, call *control.ServiceCall) ([]byte, error) {
		return service.CallService(ctx, &modpublish.ServiceCall{
			Mod: call.GetMod(), Service: call.GetService(), Method: call.GetMethod(), Payload: call.GetPayload(),
		})
	}, nil
}

// readRenderer returns the built renderer the game draws the mods'
// interfaces with.
func readRenderer(ctx context.Context) (*mount.Renderer, error) {
	// Read the renderer and layout from the installed library.
	library, err := js.Library(ctx)
	if err != nil {
		return nil, err
	}
	script, err := os.ReadFile(filepath.Join(library, js.Renderer))
	if err != nil {
		return nil, err
	}
	layout, err := os.ReadFile(filepath.Join(library, js.LayoutLibrary))
	if err != nil {
		return nil, err
	}
	return &mount.Renderer{Script: script, Layout: layout}, nil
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

// consoleService is the mod-hosted service whose "run" method evaluates a
// console snippet and returns its formatted output.
const consoleService = "console"

// waitSession waits for the session to end, or ends it on Ctrl-C. Each line
// of standard input that starts with > runs in the mod that started last, as
// a line at its language's console. In the sandbox every other line is the
// player's command. With --json each line is a cli.Input, and the session
// also ends when standard input closes, because a program cannot send Ctrl-C
// to a Windows process.
func waitSession(c *cli.Context, out *output.Printer, running server) error {
	// Read the lines, and stop on closed input for a program.
	ctx, cancel := context.WithCancel(c.Context)
	defer cancel()
	box, _ := running.(*sandbox.Sandbox)
	go func() {
		lines := bufio.NewScanner(os.Stdin)
		for lines.Scan() {
			input(ctx, out, running, box, lines.Text())
		}
		if out.JSON {
			cancel()
		}
	}()

	// A stop the user asked for is not an error.
	stop := context.AfterFunc(ctx, running.Stop)
	defer stop()
	err := running.Wait()
	if ctx.Err() != nil {
		return nil
	}
	return errors.Wrap(err, "the server stopped")
}

// input takes one line of standard input: a console line for a mod, or the
// player's input for the sandbox's mods, box, which is nil in the game. A
// person types the line; a program sends a cli.Input as JSON.
func input(ctx context.Context, out *output.Printer, running server, box *sandbox.Sandbox, line string) {
	// Read a program's input; a person's line is a console line or a command.
	in := &modcli.Input{Body: &modcli.Input_Command{Command: line}}
	if code, console := strings.CutPrefix(strings.TrimSpace(line), ">"); console {
		in = &modcli.Input{Body: &modcli.Input_Console{Console: &modcli.ConsoleLine{Code: code}}}
	}
	if out.JSON {
		in = &modcli.Input{}
		if err := in.UnmarshalJSON([]byte(line)); err != nil {
			out.Note("the input is not a cli.Input:", err)
			return
		}
	}

	// Run a console line in its mod, or in the one that started last.
	if console := in.GetConsole(); console != nil {
		call := &control.ModCall{
			Mod:     console.GetMod(),
			Service: consoleService,
			Method:  "run",
			Payload: []byte(strings.TrimSpace(console.GetCode())),
			Id:      console.GetId(),
		}
		if call.Mod == "" {
			call.Mod = out.Started()
		}
		switch {
		case call.Mod == "":
			out.Note("no mod is running yet to take the line")
		case len(call.Payload) != 0:
			_ = running.Call(ctx, call)
		}
		return
	}

	// The rest is the player's input: the sandbox takes it as the stand-in
	// player, and a game session delivers it to the host as the first
	// connected human, as a command typed in that player's game would.
	if box == nil {
		if game, ok := running.(*session.Session); ok {
			if note := deliverGame(ctx, game, in); note != "" {
				out.Note(note)
			}
			return
		}
		if strings.TrimSpace(line) != "" && !out.JSON {
			out.Note("type commands in the game's chat; a line that starts with > runs in the mod")
		}
		return
	}
	if note := deliver(ctx, box, in); note != "" {
		out.Note(note)
	}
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

// deliverGame sends in to a game session's host as a console command from
// the first connected human, or the stand-in player without a game, and
// returns a line for the creator when it cannot, or empty. The host reports a
// command no mod took as a CommandFailed event.
func deliverGame(ctx context.Context, game *session.Session, in *modcli.Input) string {
	// Only a command or a press travels as a console command.
	if in.GetChange() != nil || in.GetWindow() != nil {
		return "input changes and list rows reach the mods only with --sandbox"
	}
	line := commandLine(in)
	if line == "" {
		return ""
	}
	if err := game.Command(ctx, line); err != nil && ctx.Err() == nil {
		return err.Error()
	}
	return ""
}

// deliver presses the button or sends the command in to the sandbox's mods,
// and returns a line for the creator when no mod received it, or empty.
func deliver(ctx context.Context, box *sandbox.Sandbox, in *modcli.Input) string {
	// Press the button, or send the layout's press; a press the game would
	// refuse says why.
	if press := in.GetPress(); press != nil {
		pressed, err := box.Press(ctx, press.GetMod(), press.GetSlot(), press.GetNode(), press.GetAction(), press.GetPayload())
		if err != nil && ctx.Err() == nil {
			return press.GetMod() + ": " + err.Error()
		}
		if err == nil && !pressed {
			return press.GetMod() + " is not running to receive the press"
		}
		return ""
	}

	// Change the input.
	if change := in.GetChange(); change != nil {
		changed, err := box.Input(ctx, change.GetMod(), change.GetEvent())
		if err == nil && !changed {
			return change.GetMod() + " is not running to receive the change"
		}
		return ""
	}

	// Pass on the rows a list's renderer asks for.
	if window := in.GetWindow(); window != nil {
		asked, err := box.Window(ctx, window.GetMod(), window.GetEvent())
		if err == nil && !asked {
			return window.GetMod() + " is not running to receive the window"
		}
		return ""
	}

	// Send the command.
	command := strings.TrimSpace(in.GetCommand())
	handled, err := box.Command(ctx, command)
	if err == nil && !handled && command != "" {
		return "no mod handled " + command
	}
	return ""
}
