// Package render draws the game's models and maps to pictures through Studio's
// page in a headless browser.
package render

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/paralin/modlock/cmd/modlock/internal/game"
	"github.com/paralin/modlock/cmd/modlock/internal/loopback"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/internal/studio"
	"github.com/paralin/modlock/js"
	"github.com/pkg/errors"
)

// pageStart is how long the headless page may take to ask for its shots, and
// pageStall how long it may then take over one, past the page's own limit for
// a map on a PC without a GPU.
const (
	pageStart = time.Minute
	pageStall = 31 * time.Minute
)

// Options describe the pictures to draw.
type Options struct {
	// Models are the [NAME=]MODEL words, and List a file with more.
	Models []string
	List   string
	// Views are NAME:YAW:PITCH words, and Turntable how many views circle each
	// model at TurntablePitch.
	Views          []string
	Turntable      int
	TurntablePitch float64
	// Fov, Size, Margin and Tint frame and color a model.
	Fov, Margin float64
	Size        int
	Tint        string
	// Map is the map to draw instead, or empty, from the cameras in Poses and
	// in the file PosesFile.
	Map       string
	Poses     []string
	PosesFile string
	// Width, Height and Exposure describe a map's picture.
	Width, Height int
	Exposure      float64
	// Dir takes the pictures.
	Dir string
	// Browser is the Chromium to draw in, empty to find one, or none to print
	// the page's address instead, which Port serves.
	Browser string
	Port    int
	// Most refuses a job of more shots, unless zero.
	Most int
}

// Defaults are the options of a command with no flags.
func Defaults() Options {
	return Options{TurntablePitch: 15, Fov: 30, Margin: 0.04, Size: 1024, Tint: "ffffff", Width: 1920, Height: 1080, Dir: "."}
}

// Run draws the pictures options describe and saves each as the page sends it,
// then passes it to drawn, from one goroutine at a time. A shot that failed
// has no file. It returns how many shots there were once each was drawn or
// failed. After an error, drawn may still be running.
func Run(ctx context.Context, out *output.Printer, options Options, drawn func(Picture, *studio.ShotResult)) (int, error) {
	// List the shots and the file each one saves.
	list := listModels
	if options.Map != "" {
		list = listMap
	}
	work, err := list(ctx, out, options)
	if err != nil {
		return 0, err
	}
	if options.Most != 0 && len(work.shots) > options.Most {
		return 0, errors.Errorf("that is %d pictures, more than the %d that fit in one answer", len(work.shots), options.Most)
	}
	if err := os.MkdirAll(options.Dir, 0o755); err != nil {
		return 0, err
	}

	// Draw them, saving each.
	err = work.draw(ctx, out, options, studio.NewRender(work.shots, func(index int, result *studio.ShotResult) error {
		if result.GetError() == "" {
			if err := os.WriteFile(work.pictures[index].File, result.GetPng(), 0o644); err != nil {
				return err
			}
		}
		drawn(work.pictures[index], result)
		return nil
	}))
	if err != nil {
		return 0, err
	}
	return len(work.shots), nil
}

// draw serves the page with rendering to a browser until every shot was drawn
// or failed. The page, the wait and a browser it started end with it, so none
// outlives the job.
func (j *job) draw(ctx context.Context, out *output.Printer, options Options, rendering *studio.Render) error {
	// Find the browser, unless a person opens the page in their own.
	exe := ""
	if options.Browser != "none" {
		var err error
		if exe, err = findChromium(options.Browser); err != nil {
			return err
		}
	}

	// Serve the page.
	listener, err := loopback.Listen(options.Port)
	if err != nil {
		return err
	}
	address := "http://" + listener.Addr().String() + studio.RenderPage
	drawing, cancel := context.WithCancel(ctx)
	var running sync.WaitGroup
	defer running.Wait()
	defer cancel()
	served := make(chan error, 1)
	running.Go(func() { served <- loopback.Serve(drawing, listener, studio.Handler(j.page, j.assets, rendering)) })

	// Open it. A person opens it in their own time, so only a browser started
	// here has limits.
	left := make(chan error, 1)
	start, stall := pageStart, pageStall
	if exe == "" {
		start, stall = 0, 0
		out.Field("open", address)
	} else {
		running.Go(func() { left <- runHeadless(drawing, exe, address) })
	}

	// Wait for every shot, the browser leaving early or an interrupt.
	finished := make(chan error, 1)
	running.Go(func() { finished <- rendering.Wait(drawing, start, stall) })
	select {
	case err = <-finished:
	case err = <-left:
		err = errors.Wrap(orExited(err), "the browser left before every shot was drawn")
	case err = <-served:
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// Picture is the file a shot is saved to and what it shows.
type Picture struct{ File, Subject string }

// job is the shots to draw through the page from assets, and the picture each
// one saves.
type job struct {
	page     string
	assets   *studio.Assets
	shots    []*studio.Shot
	pictures []Picture
}

// add adds shot, which saves picture.
func (j *job) add(shot *studio.Shot, picture Picture) {
	j.shots = append(j.shots, shot)
	j.pictures = append(j.pictures, picture)
}

// openJob opens Studio's page and the game's archive with the archives given
// over it, for a job with no shots yet.
func openJob(ctx context.Context, out *output.Printer, over ...string) (*job, error) {
	page, assets, err := Open(ctx, out, over...)
	if err != nil {
		return nil, err
	}
	if err := assets.Err(); err != nil {
		return nil, err
	}
	return &job{page: page, assets: assets}, nil
}

// Open builds or unpacks Studio's page and opens the game's archive with the
// archives given over it. It prints where the archive is, or why it is
// unavailable, which the returned Assets also reports through Err.
func Open(ctx context.Context, out *output.Printer, over ...string) (string, *studio.Assets, error) {
	// Build or unpack the page with the rest of the library.
	library, err := js.Library(ctx)
	if err != nil {
		return "", nil, err
	}
	page := filepath.Join(library, js.Studio)

	// Open the game's archive.
	dir, err := game.Dir()
	var assets *studio.Assets
	if err != nil {
		assets = studio.Unavailable(err)
	} else {
		assets = studio.OpenAssets(game.ArchivesIn(dir), over...)
	}
	if reason := assets.Reason(); reason != "" {
		out.Mark(output.Warning, "no game assets: "+reason)
	} else {
		out.Field("game", dir)
	}
	return page, assets, nil
}
