package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/internal/studio"
	"github.com/pkg/errors"
)

// maxPictureSide is the longest side a map's picture may have, which every
// GPU that runs the game can draw.
const maxPictureSide = 8192

// pageStart is how long the headless page may take to ask for its shots, and
// pageStall how long it may then take over one, past the page's own limit for
// a map on a PC without a GPU.
const (
	pageStart = time.Minute
	pageStall = 31 * time.Minute
)

// studioRenderCommand draws models from the game's archive to PNG files
// with a transparent ground, or a map from cameras inside it, through
// Studio's page in a headless browser.
func studioRenderCommand(out *output.Printer) *cli.Command {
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
			// Draw the pictures, counting failures.
			out.Header("studio render", "")
			options, err := readRenderOptions(c)
			if err != nil {
				return err
			}
			failed := 0
			shots, err := render(c.Context, out, options, func(picture renderOutput, result *studio.ShotResult) {
				for _, missing := range result.GetMissing() {
					out.Mark(output.Warning, picture.subject+": drawn without "+missing)
				}
				if result.GetError() != "" {
					failed++
					out.Mark(output.Failure, picture.subject+": "+result.GetError())
					return
				}
				if load := result.GetLoadMs(); load != 0 {
					out.Field("loaded", fmt.Sprintf("%s in %.1f s", picture.subject, float64(load)/1000))
				}
				out.Mark(output.Done, fmt.Sprintf("%s (%.1f s)", picture.file, float64(result.GetDrawMs())/1000))
			})
			if err != nil {
				return err
			}
			out.Field("rendered", fmt.Sprintf("%d of %d shots", shots-failed, shots))
			if failed != 0 {
				return errors.Errorf("%d shots failed", failed)
			}
			return nil
		},
	}
}

// renderOptions describe the pictures studioRenderCommand's flags ask for.
type renderOptions struct {
	// targets are the [NAME=]MODEL words, and list a file with more.
	targets []string
	list    string
	// views are the --view flags, and turntable how many views circle each
	// model at turntablePitch.
	views          []string
	turntable      int
	turntablePitch float64
	// fov, size, margin and tint frame and color a model.
	fov, margin float64
	size        int
	tint        string
	// world is the map to draw instead, or empty, from the --pose flags in
	// poses and the file posesFile.
	world     string
	poses     []string
	posesFile string
	// width, height and exposure describe a map's picture.
	width, height int
	exposure      float64
	// dir takes the pictures.
	dir string
	// browser is the Chromium to draw in, empty to find one, or none to print
	// the page's address instead, which port serves.
	browser string
	port    int
	// most refuses a job of more shots, unless zero.
	most int
}

// defaultRenderOptions are the options of a command with no flags.
func defaultRenderOptions() renderOptions {
	return renderOptions{turntablePitch: 15, fov: 30, margin: 0.04, size: 1024, tint: "ffffff", width: 1920, height: 1080, dir: "."}
}

// readRenderOptions reads the command's flags, refusing those of a model for a
// map and the other way around.
func readRenderOptions(c *cli.Context) (renderOptions, error) {
	// Read each flag.
	options := renderOptions{
		targets:        c.Args().Slice(),
		list:           c.String("list"),
		views:          c.StringSlice("view"),
		turntable:      c.Int("turntable"),
		turntablePitch: c.Float64("turntable-pitch"),
		fov:            c.Float64("fov"),
		margin:         c.Float64("margin"),
		size:           c.Int("size"),
		tint:           c.String("tint"),
		world:          c.String("map"),
		poses:          c.StringSlice("pose"),
		posesFile:      c.String("poses"),
		width:          c.Int("width"),
		height:         c.Int("height"),
		exposure:       c.Float64("exposure"),
		dir:            c.String("out"),
		browser:        c.String("browser"),
		port:           c.Int("port"),
	}

	// Refuse the ones that do nothing.
	if options.world == "" {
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

// render draws the pictures options describe and saves each as the page sends
// it, then passes it to drawn, from one goroutine at a time. A shot that
// failed has no file. It returns how many shots there were once each was drawn
// or failed. After an error, drawn may still be running.
func render(ctx context.Context, out *output.Printer, options renderOptions, drawn func(renderOutput, *studio.ShotResult)) (int, error) {
	// List the shots and the file each one saves.
	list := modelJob
	if options.world != "" {
		list = mapJob
	}
	page, assets, shots, outputs, err := list(ctx, out, options)
	if err != nil {
		return 0, err
	}
	if options.most != 0 && len(shots) > options.most {
		return 0, errors.Errorf("that is %d pictures, more than the %d that fit in one answer", len(shots), options.most)
	}
	if err := os.MkdirAll(options.dir, 0o755); err != nil {
		return 0, err
	}
	job := studio.NewRender(shots, func(index int, result *studio.ShotResult) error {
		if result.GetError() == "" {
			if err := os.WriteFile(outputs[index].file, result.GetPng(), 0o644); err != nil {
				return err
			}
		}
		drawn(outputs[index], result)
		return nil
	})

	// Serve the page and draw the job in the browser.
	listener, err := listenLoopback(options.port)
	if err != nil {
		return 0, err
	}
	address := "http://" + listener.Addr().String() + studio.RenderPage
	browsingCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- serveStudio(browsingCtx, listener, studio.Handler(page, assets, job)) }()
	browserDone := make(chan error, 1)
	browsing := false
	if options.browser == "none" {
		out.Field("open", address)
	} else {
		exe, err := findChromium(options.browser)
		if err != nil {
			return 0, err
		}
		browsing = true
		go func() { browserDone <- runHeadless(browsingCtx, exe, address) }()
	}

	// On every return, stop the browser and wait until it has exited and its
	// profile is removed, so none outlives the job.
	defer func() {
		cancel()
		if browsing {
			<-browserDone
		}
	}()

	// Wait for every shot, the browser leaving early or an interrupt. A person
	// opens the page in their own time.
	finished := make(chan error, 1)
	go func() {
		start, stall := pageStart, pageStall
		if !browsing {
			start, stall = 0, 0
		}
		finished <- job.Wait(ctx, start, stall)
	}()
	select {
	case err := <-finished:
		return len(shots), err
	case err := <-browserDone:
		browsing = false
		return 0, errors.Wrap(orExited(err), "the browser left before every shot was drawn")
	case err := <-served:
		return 0, err
	}
}

// renderOutput is the file a shot's picture is saved to and what it shows.
type renderOutput struct{ file, subject string }

// modelJob opens the game's assets and lists a shot of each model named at
// each view.
func modelJob(ctx context.Context, out *output.Printer, options renderOptions) (string, *studio.Assets, []*studio.Shot, []renderOutput, error) {
	// Read the model tint before opening the archive or starting a browser.
	fail := func(err error) (string, *studio.Assets, []*studio.Shot, []renderOutput, error) {
		return "", nil, nil, nil, err
	}
	tintText := strings.TrimPrefix(options.tint, "#")
	tintColor, tintErr := strconv.ParseUint(tintText, 16, 24)
	if tintErr != nil || len(tintText) != 6 {
		return fail(errors.New("tint must be six hexadecimal RGB digits"))
	}
	tint := []float32{float32((tintColor>>16)&255) / 255, float32((tintColor>>8)&255) / 255, float32(tintColor&255) / 255}

	// Read the views and the models' names and patterns.
	views, err := renderViews(options.views, options.turntable, options.turntablePitch)
	if err != nil {
		return fail(err)
	}
	targets := slices.Clone(options.targets)
	if file := options.list; file != "" {
		listed, err := readRenderList(file)
		if err != nil {
			return fail(err)
		}
		targets = append(targets, listed...)
	}
	if len(targets) == 0 {
		return fail(errors.New("name at least one model, or a map with --map"))
	}

	// Open the archive and find every model.
	page, assets, err := openStudio(ctx, out)
	if err != nil {
		return fail(err)
	}
	if err := assets.Err(); err != nil {
		return fail(err)
	}
	models, err := matchModels(assets, targets)
	if err != nil {
		return fail(err)
	}

	// List a shot for each model at each view.
	var shots []*studio.Shot
	var outputs []renderOutput
	for _, model := range models {
		for _, view := range views {
			shots = append(shots, &studio.Shot{Subject: &studio.Shot_Model{Model: &studio.ModelShot{
				Model:  model.path,
				Tint:   tint,
				Yaw:    view.yaw,
				Pitch:  view.pitch,
				Fov:    float32(options.fov),
				Size:   uint32(options.size),
				Margin: float32(options.margin),
			}}})
			outputs = append(outputs, renderOutput{filepath.Join(options.dir, model.name+"-"+view.name+".png"), model.path})
		}
	}
	return page, assets, shots, outputs, nil
}

// mapJob opens the game's assets, with a loose map's archive over them, and
// lists a shot of the map from each pose.
func mapJob(ctx context.Context, out *output.Printer, options renderOptions) (string, *studio.Assets, []*studio.Shot, []renderOutput, error) {
	// Refuse to draw both.
	fail := func(err error) (string, *studio.Assets, []*studio.Shot, []renderOutput, error) {
		return "", nil, nil, nil, err
	}
	if len(options.targets) != 0 {
		return fail(errors.New("name either models or a --map, not both"))
	}

	// Read the poses and the pictures' size.
	poses, err := mapPoses(options.poses, options.posesFile)
	if err != nil {
		return fail(err)
	}
	width, height := options.width, options.height
	if min(width, height) < 1 || max(width, height) > maxPictureSide {
		return fail(errors.Errorf("a picture's sides must be from 1 to %d pixels", maxPictureSide))
	}

	// Open the archives and find the map's world.
	page, assets, err := openStudio(ctx, out, mapArchives(options.world)...)
	if err != nil {
		return fail(err)
	}
	if err := assets.Err(); err != nil {
		return fail(err)
	}
	name, world, err := findWorld(assets, options.world)
	if err != nil {
		return fail(err)
	}
	shots, outputs := mapShots(name, world, poses, options.dir, uint32(width), uint32(height), float32(options.exposure))
	return page, assets, shots, outputs, nil
}

// renderView is one camera position around a model.
type renderView struct {
	name       string
	yaw, pitch float32
}

// renderViews reads the --view flags, or the default pair, then adds n
// turntable views at pitch.
func renderViews(flags []string, n int, pitch float64) ([]renderView, error) {
	if len(flags) == 0 && n == 0 {
		flags = []string{"left:35:15", "right:-35:15"}
	}
	var views []renderView
	for _, flag := range flags {
		parts := strings.Split(flag, ":")
		if len(parts) != 3 || parts[0] == "" {
			return nil, errors.Errorf("view %q is not NAME:YAW:PITCH", flag)
		}
		yaw, err := strconv.ParseFloat(parts[1], 32)
		if err != nil {
			return nil, errors.Wrapf(err, "view %q", flag)
		}
		p, err := strconv.ParseFloat(parts[2], 32)
		if err != nil {
			return nil, errors.Wrapf(err, "view %q", flag)
		}
		views = append(views, renderView{parts[0], float32(yaw), float32(p)})
	}
	for i := range n {
		yaw := float32(360 * i / n)
		views = append(views, renderView{fmt.Sprintf("yaw%03.0f", yaw), yaw, float32(pitch)})
	}
	return views, nil
}

// readRenderList reads the models a list file names, one per line, skipping
// blank lines and comments.
func readRenderList(file string) ([]string, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var targets []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line, _, _ := strings.Cut(scanner.Text(), "#")
		if line = strings.TrimSpace(line); line != "" {
			targets = append(targets, line)
		}
	}
	return targets, scanner.Err()
}

// renderModel is a model to draw and the name its pictures take.
type renderModel struct{ name, path string }

// matchModels finds the models each [NAME=]MODEL target names. A named
// target must match one model; a pattern's models take their file names.
func matchModels(assets *studio.Assets, targets []string) ([]renderModel, error) {
	var models []renderModel
	for _, target := range targets {
		name, pattern, named := strings.Cut(target, "=")
		if !named {
			pattern = target
		}
		found, err := assets.Match(pattern)
		if err != nil {
			return nil, errors.Wrapf(err, "model %q", target)
		}
		if len(found) == 0 {
			return nil, errors.Errorf("no model in the archive matches %q", pattern)
		}
		if named && len(found) > 1 {
			return nil, errors.Errorf("%q matches %d models; a named model must match one", target, len(found))
		}
		for _, p := range found {
			if !named {
				name = strings.TrimSuffix(path.Base(p), ".vmdl_c")
			}
			models = append(models, renderModel{name, p})
		}
	}
	return models, nil
}

// findChromium returns the Chromium to draw in: path when given, else the
// first Chromium or Chrome on the PATH or in its usual install place.
func findChromium(given string) (string, error) {
	if given != "" {
		return given, nil
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome"} {
		if exe, err := exec.LookPath(name); err == nil {
			return exe, nil
		}
	}
	var places []string
	switch runtime.GOOS {
	case "darwin":
		places = []string{
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		}
	case "windows":
		for _, root := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LocalAppData")} {
			if root != "" {
				places = append(places, filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"))
			}
		}
	}
	for _, place := range places {
		if _, err := os.Stat(place); err == nil {
			return place, nil
		}
	}
	return "", errors.New("no Chromium found; pass its path with --browser, or --browser none to open the page yourself")
}

// runHeadless opens address in a headless Chromium with a fresh profile,
// drawing WebGL in software when the PC has no GPU it can use, until ctx
// ends or the browser exits.
func runHeadless(ctx context.Context, exe, address string) error {
	profile, err := os.MkdirTemp("", "modlock-render-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(profile)
	args := []string{
		"--headless=new",
		"--user-data-dir=" + profile,
		"--no-first-run",
		"--enable-unsafe-swiftshader",
		"--ignore-gpu-blocklist",
		"--window-size=640,480",
	}
	if runtime.GOOS == "linux" {
		// A headless Chromium on Linux passes over the GPU unless told to
		// reach it through Vulkan, and still draws in software without one.
		args = append(args, "--use-angle=vulkan", "--enable-features=Vulkan")
	}
	cmd := exec.CommandContext(ctx, exe, append(args, address)...)
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return errors.Wrap(err, lastLine(string(output)))
	}
	return nil
}

// orExited is err, or an error saying the browser exited when it gave none.
func orExited(err error) error {
	if err == nil {
		return errors.New("browser exited")
	}
	return err
}

// lastLine returns the last nonblank line of text.
func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return lines[len(lines)-1]
}
