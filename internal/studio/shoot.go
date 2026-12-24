package studio

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/paralin/modlock/internal/report"
	"github.com/pkg/errors"
)

// pageStart is how long the headless page may take to ask for its shots, and
// pageStall how long it may then take over one, past the page's own limit for
// a map on a PC without a GPU.
const (
	pageStart = time.Minute
	pageStall = 31 * time.Minute
)

// NoBrowser draws in whatever browser a person opens the printed address in.
const NoBrowser = "none"

// Shoot draws pictures of assets in Studio's page and saves each as the page
// sends it, reporting each to send. It serves the page, from the directory
// page, on listener, and opens it in the Chromium at browser, in one it finds
// when browser is empty, or in none for NoBrowser. A shot that fails leaves the
// others to finish, and is an error at the end.
func Shoot(ctx context.Context, listener net.Listener, page string, assets *Assets, pictures []Picture, browser string, send report.Func) error {
	return ShootEach(ctx, listener, page, assets, pictures, browser, send, nil)
}

// ShootEach is Shoot, calling each (when non-nil) after every shot result.
func ShootEach(ctx context.Context, listener net.Listener, page string, assets *Assets, pictures []Picture, browser string, send report.Func, each func(Picture, *ShotResult)) error {
	// Save each picture as the page sends it, counting failures.
	failed := 0
	shots := make([]*Shot, len(pictures))
	for i, picture := range pictures {
		shots[i] = picture.Shot
	}
	render := NewRender(shots, func(index int, result *ShotResult) error {
		drawn, err := pictures[index].save(result, send)
		if !drawn {
			failed++
		}
		if each != nil {
			each(pictures[index], result)
		}
		return err
	})

	// Serve the page, and draw the job in the browser. On every return, stop
	// the browser and wait until it has exited and its profile is removed, so
	// none outlives the command.
	ctx, cancel := context.WithCancel(ctx)
	served, left := make(chan error, 1), make(chan error, 1)
	go func() { served <- Serve(ctx, listener, Handler(page, assets, render)) }()
	address := "http://" + listener.Addr().String() + RenderPage
	start, stall := pageStart, pageStall
	if browser == NoBrowser {
		// A person opens the page in their own time.
		defer cancel()
		send(report.Field("open", address))
		start, stall = 0, 0
	} else {
		exe, err := findChromium(browser)
		if err != nil {
			cancel()
			return err
		}
		go func() {
			defer close(left)
			left <- runHeadless(ctx, exe, address)
		}()
		defer func() {
			cancel()
			for range left {
			}
		}()
	}

	// Wait for every shot, the browser leaving early or an interrupt.
	drawn := make(chan error, 1)
	go func() { drawn <- render.Wait(ctx, start, stall) }()
	select {
	case err := <-drawn:
		if err != nil {
			return err
		}
	case err := <-left:
		return errors.Wrap(orExited(err), "the browser left before every shot was drawn")
	case err := <-served:
		return err
	}
	send(report.Field("rendered", fmt.Sprintf("%d of %d shots", len(shots)-failed, len(shots))))
	if failed != 0 {
		return errors.Errorf("%d shots failed", failed)
	}
	return nil
}

// save writes the picture in result to its file and reports it, and returns
// whether the page drew one.
func (p Picture) save(result *ShotResult, send report.Func) (bool, error) {
	// Say what the page could not draw.
	for _, missing := range result.GetMissing() {
		send(report.Note(report.Warn, p.Subject+": drawn without "+missing))
	}
	if result.GetError() != "" {
		send(report.Note(report.Fail, p.Subject+": "+result.GetError()))
		return false, nil
	}

	// Save the picture.
	if err := os.WriteFile(p.File, result.GetPng(), 0o644); err != nil {
		return true, err
	}
	if load := result.GetLoadMs(); load != 0 {
		send(report.Field("loaded", fmt.Sprintf("%s in %.1f s", p.Subject, float64(load)/1000)))
	}
	send(report.Note(report.Good, fmt.Sprintf("%s (%.1f s)", p.File, float64(result.GetDrawMs())/1000)))
	return true, nil
}

// Serve serves handler on listener until ctx ends.
func Serve(ctx context.Context, listener net.Listener, handler http.Handler) error {
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	defer context.AfterFunc(ctx, func() { _ = server.Close() })()
	if err := server.Serve(listener); err != http.ErrServerClosed {
		return err
	}
	return nil
}

// findChromium returns the Chromium to draw in: path when given, else the
// first Chromium or Chrome on the PATH or in its usual install place.
func findChromium(given string) (string, error) {
	// Take the one given, or one on the PATH.
	if given != "" {
		return given, nil
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable", "chrome"} {
		if exe, err := exec.LookPath(name); err == nil {
			return exe, nil
		}
	}

	// Look where each system installs it.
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
	// Make the profile.
	profile, err := os.MkdirTemp("", "modlock-render-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(profile)

	// Choose how it draws.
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

	// Run it. An end that ctx asked for is not an error.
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
