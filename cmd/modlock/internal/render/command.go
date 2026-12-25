package render

import (
	"fmt"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/internal/studio"
	"github.com/pkg/errors"
)

// Command draws models from the game's archive to PNG files with a
// transparent ground, or a map from cameras inside it, through
// Studio's page in a headless browser.
func Command(out *output.Printer) *cli.Command {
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
		Action: func(c *cli.Context) error { return drawPictures(c, out) },
	}
}

// drawPictures draws the pictures the command's flags describe, printing each
// as it is saved, and fails when any of them did.
func drawPictures(c *cli.Context, out *output.Printer) error {
	// Read what to draw.
	out.Header("studio render", "")
	options, err := readOptions(c)
	if err != nil {
		return err
	}

	// Draw the pictures, counting failures.
	failed := 0
	shots, err := Run(c.Context, out, options, func(picture Picture, result *studio.ShotResult) {
		if !printResult(out, picture, result) {
			failed++
		}
	})
	if err != nil {
		return err
	}

	// Say how many there are.
	out.Field("rendered", fmt.Sprintf("%d of %d shots", shots-failed, shots))
	if failed != 0 {
		return errors.Errorf("%d shots failed", failed)
	}
	return nil
}

// printResult prints how a shot of picture went and what it was drawn without,
// and reports whether it has a file.
func printResult(out *output.Printer, picture Picture, result *studio.ShotResult) bool {
	// Name what is missing, even from a shot that failed.
	for _, missing := range result.GetMissing() {
		out.Mark(output.Warning, picture.Subject+": drawn without "+missing)
	}
	if result.GetError() != "" {
		out.Mark(output.Failure, picture.Subject+": "+result.GetError())
		return false
	}

	// Name the file, and how long it took.
	if load := result.GetLoadMs(); load != 0 {
		out.Field("loaded", fmt.Sprintf("%s in %.1f s", picture.Subject, float64(load)/1000))
	}
	out.Mark(output.Done, fmt.Sprintf("%s (%.1f s)", picture.File, float64(result.GetDrawMs())/1000))
	return true
}

// readOptions reads the command's flags, refusing those of a model for a
// map and the other way around.
func readOptions(c *cli.Context) (Options, error) {
	// Read each flag.
	options := Options{
		Models:         c.Args().Slice(),
		List:           c.String("list"),
		Views:          c.StringSlice("view"),
		Turntable:      c.Int("turntable"),
		TurntablePitch: c.Float64("turntable-pitch"),
		Fov:            c.Float64("fov"),
		Margin:         c.Float64("margin"),
		Size:           c.Int("size"),
		Tint:           c.String("tint"),
		Map:            c.String("map"),
		Poses:          c.StringSlice("pose"),
		PosesFile:      c.String("poses"),
		Width:          c.Int("width"),
		Height:         c.Int("height"),
		Exposure:       c.Float64("exposure"),
		Dir:            c.String("out"),
		Browser:        c.String("browser"),
		Port:           c.Int("port"),
	}

	// Refuse the ones that do nothing.
	if options.Map == "" {
		for _, flag := range []string{"pose", "poses", "width", "height", "exposure"} {
			if c.IsSet(flag) {
				return options, errors.Errorf("--%s needs --map", flag)
			}
		}
		return options, nil
	}
	for _, flag := range []string{"list", "view", "turntable", "turntable-pitch", "fov", "size", "margin", "tint"} {
		if c.IsSet(flag) {
			return options, errors.Errorf("--%s draws models and does not go with --map", flag)
		}
	}
	return options, nil
}
