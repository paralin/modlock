package play

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/background"
	"github.com/paralin/modlock/cmd/modlock/internal/build"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/server"
	"github.com/paralin/modlock/project"
	"github.com/pkg/errors"
)

// previewPort is the default loopback port of the preview page. Hyperline's
// desktop holds 4321 while it runs, so a creator can run both.
const previewPort = 4322

// Command runs built mods locally and watches source projects by default,
// optionally serving the session to friends. A watched project first calls
// offer, as DevCommand does.
func Command(out *output.Printer, offer Offer) *cli.Command {
	return &cli.Command{
		Name:  "play",
		Usage: "play mods locally or let friends join this PC's server",
		Description: "Play built mods or watch one source project, rebuilding on each save. " +
			"--watch=false uses existing builds, building projects with missing output. " +
			"Without the game, use the sandbox. Words after -- go to the mods' onStart handlers.\n\n" +
			"Examples:\n  modlock play\n  modlock play --lobby\n  modlock play --watch=false\n  modlock play --host\n  modlock play -- probe",
		ArgsUsage: "[MOD...] [-- ARG...]",
		Flags: append(slices.Clone(server.Flags),
			build.ReleaseFlag,
			&cli.BoolFlag{Name: "watch", Value: true, Usage: "build one mod project and reload it on each save; --watch=false uses existing builds"},
			&cli.BoolFlag{Name: "host", Usage: "let friends join this PC's server with a join code"},
			&cli.BoolFlag{Name: "lobby", Usage: "let friends join this PC's server through a Hyperline lobby"},
			background.StopOnExitFlag,
			&cli.UintFlag{Name: "preview-port", Value: previewPort, Usage: "the watched project's browser preview port; 0 turns it off"},
			&cli.StringFlag{
				Name:  "forward-services",
				Usage: "answer the services the mods name from the service at this origin, as your saved modlock login, in place of fixtures",
			},
		),
		Action: func(c *cli.Context) error {
			// Stop the daemon a hosted session used when the command ends, if asked.
			defer background.StopOnExit(c.Context, out, c.Bool("stop-daemon-on-exit") && (c.Bool("host") || c.Bool("lobby")))

			// Watch a source project, or find the built mods.
			paths := c.Args().Slice()
			if len(paths) == 0 {
				paths = []string{"."}
			}
			mods, watch, err := findMods(c, out, paths)
			switch {
			case err != nil:
				return err
			case watch:
				return develop(c, out, "play", offer)
			}

			// Run the session until the server stops.
			company := gather(c, out)
			options, err := server.ReadOptions(c)
			if err != nil {
				return err
			}
			cache, err := os.UserCacheDir()
			if err != nil {
				return err
			}
			running, err := server.Start(c.Context, out, options, mods, filepath.Join(cache, "modlock", "server.log"))
			if err != nil {
				return err
			}
			return run(c, out, running, company, mods)
		},
	}
}

// findMods returns the directory of each built mod paths name: a built mod's
// own, or a project's build. It builds a project that has none yet, or every
// project with --release. It reports true instead for a project to watch.
func findMods(c *cli.Context, out *output.Printer, paths []string) ([]string, bool, error) {
	mods := make([]string, 0, len(paths))
	for _, path := range paths {
		dir, err := filepath.Abs(path)
		if err != nil {
			return nil, false, err
		}

		// Watch source projects, while built mods run directly.
		opened, err := project.Open(dir)
		if err == nil {
			if c.Bool("watch") {
				if len(paths) > 1 {
					return nil, false, errors.New("watching takes one mod project; pass --watch=false to play several mods")
				}
				return nil, true, nil
			}
			dir = opened.Output()
		}
		if len(mods) == 0 {
			out.Header("play", strings.Join(paths, " "))
		}
		_, err = os.Stat(filepath.Join(dir, project.ManifestFile))
		if err != nil && opened == nil {
			return nil, false, errors.Errorf("%s is neither a mod project nor a built mod", path)
		}

		// --release rebuilds a project, so an earlier dev build never stands
		// in for the release.
		if opened != nil && (err != nil || c.Bool("release")) {
			if err := build.Project(c.Context, out, opened, build.Mode(c)); err != nil {
				return nil, false, err
			}
		}
		mods = append(mods, dir)
	}
	return mods, false, nil
}
