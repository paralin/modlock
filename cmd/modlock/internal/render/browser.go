package render

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/pkg/errors"
)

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

	// Look where this system installs it.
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
	// Give the browser a profile of its own.
	profile, err := os.MkdirTemp("", "modlock-render-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(profile)

	// Have it draw without a window.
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

	// Run it, and name the last thing it said when it fails.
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
