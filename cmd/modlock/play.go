package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/internal/build"
	"github.com/paralin/modlock/internal/play"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/session"
	"github.com/pkg/errors"
)

// previewPort is the default loopback port of the preview page. Hyperline's
// desktop holds 4321 while it runs, so a creator can run both.
const previewPort = 4322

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

// devCommand builds a mod, runs it, and reloads it on each save. It serves the
// preview page, which draws the mod's interface.
func devCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:      "dev",
		Usage:     "build the mod and run it in a local server, or in the sandbox without the game",
		ArgsUsage: "[DIRECTORY] [-- ARG...]",
		Flags: append(
			slices.Clone(sessionFlags),
			&cli.BoolFlag{
				Name:  "watch",
				Value: true,
				Usage: "rebuild the mod and reload it on each save; --watch=false builds it once",
			},
			releaseFlag,
			&cli.UintFlag{
				Name:  "preview-port",
				Value: previewPort,
				Usage: "the loopback port of the page that draws the mod's interface; 0 turns it off",
			},
		),
		Action: func(c *cli.Context) error {
			opened, err := openProject(c)
			if err != nil {
				return err
			}
			return runProject(c, out, "dev", opened)
		},
	}
}

// playCommand runs built mods, or watches one source project as dev does,
// optionally letting friends join.
func playCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:  "play",
		Usage: "play mods locally or let friends join this PC's server",
		Description: "Play built mods or watch one source project, rebuilding on each save. " +
			"--watch=false uses existing builds, building projects with missing output. " +
			"Without the game, use the sandbox. Words after -- go to the mods' onStart handlers.\n\n" +
			"Examples:\n  modlock play\n  modlock play --lobby\n  modlock play --watch=false\n  modlock play --host\n  modlock play -- probe",
		ArgsUsage: "[MOD...] [-- ARG...]",
		Flags: append(slices.Clone(sessionFlags),
			releaseFlag,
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
			// Take each path as a project or a built mod.
			mods, opened, err := findMods(c, out, c.Args().Slice())
			if err != nil {
				return err
			}
			if opened != nil {
				return runProject(c, out, "play", opened)
			}

			// Run them until the server stops.
			options, err := playOptions(c, out)
			if err != nil {
				return err
			}
			options.Mods = mods
			return play.Run(c.Context, options, out.Print)
		},
	}
}

// findMods takes each path as a project to watch or a built mod to play.
func findMods(c *cli.Context, out *printer, paths []string) ([]string, *project.Project, error) {
	if len(paths) == 0 {
		paths = []string{"."}
	}
	mods := make([]string, 0, len(paths))
	for _, path := range paths {
		// Watch a source project, unless asked not to.
		opened, err := project.Open(path)
		if err == nil && c.Bool("watch") {
			if len(paths) > 1 {
				return nil, nil, errors.New("watching takes one mod project; pass --watch=false to play several mods")
			}
			return nil, opened, nil
		}
		if len(mods) == 0 {
			out.header("play", strings.Join(paths, " "))
		}
		dir, err := playable(c, out, path, opened)
		if err != nil {
			return nil, nil, err
		}
		mods = append(mods, dir)
	}
	return mods, nil, nil
}

// playable returns the directory of the built mod at path, or of the build of
// opened, the project there. It builds a project that has no build yet. With
// --release it builds every project, so an earlier dev build never stands in
// for the release.
func playable(c *cli.Context, out *printer, path string, opened *project.Project) (string, error) {
	// Find the built mod.
	dir, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if opened != nil {
		dir = opened.Output()
	}
	_, err = os.Stat(filepath.Join(dir, project.ManifestFile))
	if opened == nil {
		if err != nil {
			return "", errors.Errorf("%s is neither a mod project nor a built mod", path)
		}
		return dir, nil
	}

	// Build the project when it needs it.
	if err != nil || c.Bool("release") {
		return dir, build.Project(c.Context, opened, buildMode(c), out.stderr, out.Print)
	}
	return dir, nil
}

// runProject runs command, which builds opened and runs it, and rebuilds and
// reloads it on each save when watching.
func runProject(c *cli.Context, out *printer, command string, opened *project.Project) error {
	// Offer the Modlock extension, once, to the editor whose terminal this
	// is, before the build's output starts.
	out.header(command, opened.Manifest.GetSlug())
	if err := offerExtensionOnce(c.Context, out); err != nil {
		return cancelled(err)
	}

	// Run it.
	options, err := playOptions(c, out)
	if err != nil {
		return err
	}
	options.Project = opened
	options.Mode, options.Watch, options.Preview = buildMode(c), c.Bool("watch"), int(c.Uint("preview-port"))
	return play.Run(c.Context, options, out.Print)
}

// checkVConsole refuses --vconsole options that contradict each other.
func checkVConsole(c *cli.Context) error {
	switch {
	case c.Uint("vconsole-port") > 65535:
		return errors.New("--vconsole-port takes a port up to 65535")
	case !c.Bool("vconsole") && c.Uint("vconsole-port") != 0:
		return errors.New("--vconsole-port needs --vconsole")
	case c.Bool("vconsole") && c.Bool("no-game"):
		return errors.New("--vconsole opens the console of the game modlock launches, so it does not go with --no-game")
	}
	return nil
}

// playOptions returns the options that the flags of dev and play share. A flag
// that only play has reads as unset in dev.
func playOptions(c *cli.Context, out *printer) (play.Options, error) {
	if err := checkVConsole(c); err != nil {
		return play.Options{}, err
	}
	sessionFile, err := hyperlineSessionFile()
	if err != nil {
		return play.Options{}, err
	}
	return play.Options{
		Version:      Version,
		Args:         startArgs(c.Context),
		Port:         uint16(c.Uint("port")),
		NoGame:       c.Bool("no-game"),
		Sandbox:      c.Bool("sandbox"),
		SandboxHost:  c.Bool("sandbox-host"),
		VConsole:     c.Bool("vconsole"),
		VConsolePort: int(c.Uint("vconsole-port")),
		Interface:    interfaceOptions(c),
		Forward:     c.String("forward-services"),
		ByCode:      c.Bool("host"),
		Lobby:       c.Bool("lobby"),
		SessionFile: sessionFile,
		Connect:     connectDaemon,
		Input:       os.Stdin,
		Program:     out.json,
		Output:      out.stderr,
	}, nil
}

// interfaceOptions returns how the game reads the mods' interfaces, as
// interfaceFlags say.
func interfaceOptions(c *cli.Context) play.Interface {
	return play.Interface{Port: uint16(c.Uint("ui-port")), Relay: c.String("ui-relay")}
}

// joinCommand joins a session another PC hosts and launches Deadlock into it.
func joinCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:      "join",
		Usage:     "join a session another PC hosts with modlock play --host or --lobby, by its join code or lobby link, and launch Deadlock into it",
		ArgsUsage: "CODE|LINK",
		Flags: append([]cli.Flag{
			&cli.BoolFlag{Name: "no-game", Usage: "only serve the session; join it yourself with the console line"},
			&cli.StringFlag{Name: "origin", Value: publish.DefaultOrigin, Usage: "the Hyperline service whose lobby links join takes"},
		}, interfaceFlags...),
		Action: func(c *cli.Context) error {
			// Read the code or the link.
			target := c.Args().First()
			if target == "" {
				return errors.New("pass the join code or lobby link modlock play printed")
			}
			out.header("join", target)

			// Join until the session ends.
			service, err := hyperlineService(c.String("origin"))
			if err != nil {
				return err
			}
			return play.Join(c.Context, play.JoinOptions{
				Target:    target,
				NoGame:    c.Bool("no-game"),
				Interface: interfaceOptions(c),
				Service:   service,
				Connect:   connectDaemon,
			}, out.Print)
		},
	}
}
