package main

import (
	"context"
	"os"
	"path/filepath"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/internal/build"
	"github.com/paralin/modlock/internal/play"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/internal/studio"
	"github.com/paralin/modlock/js"
	"github.com/pkg/errors"
)

// studioCommand serves Modlock Studio on a loopback port until interrupted.
func studioCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:  "studio",
		Usage: "open Modlock Studio in a browser to browse the game's assets",
		Description: "Modlock Studio reads the game's models, materials, textures and sounds from your own\n" +
			"Deadlock install, found through Steam or DEADLOCK_DIR, and previews them in the page.",
		Flags: []cli.Flag{
			&cli.IntFlag{Name: "port", Value: 7777, Usage: "the loopback `PORT` to serve on, or a free one when taken"},
		},
		Subcommands: []*cli.Command{studioRenderCommand(out)},
		Action: func(c *cli.Context) error {
			// Open the game's archive; without it the page still serves and
			// says why.
			out.header("studio", "")
			page, assets, err := openStudio(c.Context, out)
			if err != nil {
				return err
			}

			// Serve the page until interrupted.
			listener, err := play.Listen(c.Int("port"))
			if err != nil {
				return err
			}
			out.Print(report.Field("studio", "http://"+listener.Addr().String()+"/"))
			return studio.Serve(c.Context, listener, studio.Handler(page, assets, nil))
		},
	}
}

// openStudio builds or unpacks the page and opens the game's archive with the
// archives over read over it. It reports where the archive is, or why it is
// unavailable, which the assets also say.
func openStudio(ctx context.Context, out *printer, over ...string) (string, *studio.Assets, error) {
	// Build or unpack the page with the rest of the library.
	library, err := js.Library(ctx)
	if err != nil {
		return "", nil, err
	}
	page := filepath.Join(library, js.Studio)

	// Open the game's archive.
	dir, err := build.GameDir()
	var assets *studio.Assets
	if err != nil {
		assets = studio.Unavailable(err)
	} else {
		assets = studio.OpenAssets(filepath.Join(dir, "game", "citadel"), over...)
	}
	if reason := assets.Reason(); reason != "" {
		out.Print(report.Note(report.Warn, "no game assets: "+reason))
	} else {
		out.Print(report.Field("game", dir))
	}
	return page, assets, nil
}

// modelFlags and mapFlags are the flags of studio render that go with one kind
// of picture only.
var (
	modelFlags = []string{"list", "view", "turntable", "turntable-pitch", "fov", "size", "margin", "tint"}
	mapFlags   = []string{"pose", "poses", "width", "height", "exposure"}
)

// studioRenderCommand draws models from the game's archive to PNG files
// with a transparent ground, or a map from cameras inside it, through
// Studio's page in a headless browser.
func studioRenderCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:      "render",
		Usage:     "render models, or a map from cameras inside it, to PNG files",
		ArgsUsage: "[NAME=]MODEL...",
		Description: "Each MODEL is an archive path or a pattern, such as models/props_street/*.vmdl_c, where\n" +
			"* stops at a slash. Every model is drawn alone at each view, lit by a rig that turns with the\n" +
			"camera, trimmed to the model with an even margin, and saved as NAME-VIEW.png, where NAME is\n" +
			"the model's file name unless given. A view is NAME:YAW:PITCH in degrees; yaw 0 looks at the\n" +
			"model's front and positive yaw circles counterclockwise seen from above, toward the model's left.\n\n" +
			"With --map, the pictures show a compiled map instead: NAME is an installed map, such as\n" +
			"dl_midtown, or the path of a map's .vpk, read over the game's archive. Each camera saves an\n" +
			"opaque NAME.png. A --pose is NAME:X:Y:Z:PITCH:YAW:ROLL, with :FOV to follow; a line of --poses\n" +
			"is NAME X Y Z PITCH YAW, with FOV to follow. Positions are in units and angles in degrees as\n" +
			"the game's console prints them, and FOV is the game's, the width a 4:3 screen shows.\n" +
			"The world and the props the map spawns draw with the map's baked light and reflections, its\n" +
			"runtime lights, sky, fog, haze, exposure, tone curve and bloom. The bloom and how a runtime\n" +
			"light dims with distance are approximate, runtime lights cast no shadows beyond the baked ones\n" +
			"and do not light the haze, and a map without baked reflections gets a plain stand-in.\n" +
			"Particles, light cookies, vignette, moving water and animation are not drawn. The largest maps\n" +
			"need a GPU.\n\n" +
			"The page draws in a headless Chromium found on the PATH or given by --browser; with --browser\n" +
			"none, open the printed address in any browser with WebGL 2.",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "out", Value: ".", Usage: "the `DIR` to write the pictures to"},
			&cli.StringFlag{Name: "list", Usage: "read more models from `FILE`, one [NAME=]MODEL per line; # starts a comment"},
			&cli.StringSliceFlag{Name: "view", Usage: "draw each model from `NAME:YAW:PITCH`; repeat for several (default left:35:15 and right:-35:15)"},
			&cli.IntFlag{Name: "turntable", Usage: "also draw `N` views evenly around each model, named yaw000 and on"},
			&cli.Float64Flag{Name: "turntable-pitch", Value: 15, Usage: "the turntable views' `PITCH` in degrees"},
			&cli.Float64Flag{Name: "fov", Value: 30, Usage: "the camera's vertical field of view in `DEGREES`"},
			&cli.IntFlag{Name: "size", Value: 1024, Usage: "each picture's longer side in `PIXELS`"},
			&cli.Float64Flag{Name: "margin", Value: 0.04, Usage: "the empty border as a `FRACTION` of the longer side"},
			&cli.StringFlag{Name: "tint", Value: "ffffff", Usage: "the model color as six hexadecimal RGB digits"},
			&cli.StringFlag{Name: "map", Usage: "draw the map `NAME`, an installed map or the path of a map's .vpk, instead of models"},
			&cli.StringSliceFlag{Name: "pose", Usage: "draw the map from `NAME:X:Y:Z:PITCH:YAW:ROLL[:FOV]`; repeat for several"},
			&cli.StringFlag{Name: "poses", Usage: "read more poses from `FILE`, one NAME X Y Z PITCH YAW [FOV] per line; # starts a comment"},
			&cli.IntFlag{Name: "width", Value: 1920, Usage: "a map picture's width in `PIXELS`"},
			&cli.IntFlag{Name: "height", Value: 1080, Usage: "a map picture's height in `PIXELS`"},
			&cli.Float64Flag{Name: "exposure", Usage: "brighten a map's pictures by `STOPS` over the map's own exposure"},
			&cli.StringFlag{Name: "browser", Usage: "the Chromium `PATH` to draw in, or none to print the address instead"},
			&cli.IntFlag{Name: "port", Usage: "the loopback `PORT` to serve on, or a free one when taken or zero"},
		},
		Action: func(c *cli.Context) error {
			// List the pictures, and open what they need.
			out.header("studio render", "")
			job, err := renderJob(c)
			if err != nil {
				return err
			}
			var page string
			var assets *studio.Assets
			pictures, err := job.Pictures(func(over ...string) (*studio.Assets, error) {
				var err error
				if page, assets, err = openStudio(c.Context, out, over...); err != nil {
					return nil, err
				}
				return assets, assets.Err()
			}, c.String("out"))
			if err != nil {
				return err
			}

			// Draw them.
			if err := os.MkdirAll(c.String("out"), 0o755); err != nil {
				return err
			}
			listener, err := play.Listen(c.Int("port"))
			if err != nil {
				return err
			}
			return studio.Shoot(c.Context, listener, page, assets, pictures, c.String("browser"), out.Print)
		},
	}
}

// job is what studio render draws: models or a map.
type job interface {
	// Pictures lists the pictures to save in dir.
	Pictures(open studio.Open, dir string) ([]studio.Picture, error)
}

// renderJob reads the job the flags describe, and refuses a flag of the other
// kind.
func renderJob(c *cli.Context) (job, error) {
	// Draw models unless --map names a map.
	if c.String("map") == "" {
		for _, flag := range mapFlags {
			if c.IsSet(flag) {
				return nil, errors.Errorf("--%s needs --map", flag)
			}
		}
		return &studio.Models{
			Targets:        c.Args().Slice(),
			List:           c.String("list"),
			Views:          c.StringSlice("view"),
			Turntable:      c.Int("turntable"),
			TurntablePitch: c.Float64("turntable-pitch"),
			Fov:            c.Float64("fov"),
			Size:           c.Int("size"),
			Margin:         c.Float64("margin"),
			Tint:           c.String("tint"),
		}, nil
	}

	// Draw the map.
	for _, flag := range modelFlags {
		if c.IsSet(flag) {
			return nil, errors.Errorf("--%s draws models and does not go with --map", flag)
		}
	}
	if c.Args().Present() {
		return nil, errors.New("name either models or a --map, not both")
	}
	return &studio.Map{
		Name:     c.String("map"),
		Poses:    c.StringSlice("pose"),
		File:     c.String("poses"),
		Width:    c.Int("width"),
		Height:   c.Int("height"),
		Exposure: c.Float64("exposure"),
	}, nil
}
