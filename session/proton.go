package session

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/errors"
)

// requireTool matches the runtime app a tool's toolmanifest.vdf requires.
var requireTool = regexp.MustCompile(`"require_tool_appid"\s+"(\d+)"`)

// installDir matches an app's installation directory in its appmanifest.
var installDir = regexp.MustCompile(`"installdir"\s+"([^"\\/]+)"`)

// Proton is a Steam Proton installation paired with modlock-host's dedicated
// Wine prefix. The CLI uses its own prefix rather than sharing the game's,
// because Steam runs the client under its own Proton whose wineserver would
// block waiting for the host to exit.
type Proton struct {
	// Dir is the Proton installation directory.
	Dir string
	// Prefix is the compatibility data directory of the host's prefix.
	Prefix string
	// Runtime is the run script of the Steam Linux Runtime the Proton
	// requires, or empty for a Proton that runs on the host.
	Runtime string
	// steam is the Steam installation Proton runs under.
	steam *Steam
}

// FindProton returns MODLOCK_PROTON when set, else the newest numbered Proton
// in the Steam libraries, else Proton Experimental.
func FindProton(steam *Steam) (*Proton, error) {
	// Place the prefix in the user cache.
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, errors.Wrap(err, "locate the cache directory")
	}
	proton := &Proton{Prefix: filepath.Join(cache, "modlock", "proton"), steam: steam}

	// Take the configured Proton, else the newest installed, and the runtime
	// it requires.
	proton.Dir = os.Getenv("MODLOCK_PROTON")
	if proton.Dir == "" {
		if proton.Dir, err = newestProton(steam); err != nil {
			return nil, err
		}
	}
	if proton.Runtime, err = proton.requiredRuntime(); err != nil {
		return nil, err
	}
	return proton, nil
}

// newestProton returns the newest numbered Proton in the Steam libraries,
// else Proton Experimental.
func newestProton(steam *Steam) (string, error) {
	// Rank the installed Protons by version.
	type candidate struct {
		dir     string
		version []int
	}
	var candidates []candidate
	for _, library := range steam.Libraries {
		matches, _ := filepath.Glob(filepath.Join(library, "steamapps", "common", "Proton *", "proton"))
		for _, match := range matches {
			name := strings.TrimPrefix(filepath.Base(filepath.Dir(match)), "Proton ")
			version, ok := protonVersion(name)
			if !ok && name != "- Experimental" {
				continue
			}
			candidates = append(candidates, candidate{dir: filepath.Dir(match), version: version})
		}
	}

	// Take the newest. Experimental has no version, so any numbered release
	// outranks it.
	if len(candidates) == 0 {
		return "", errors.New("cannot find Proton; install Proton in Steam or set MODLOCK_PROTON")
	}
	best := slices.MaxFunc(candidates, func(a, b candidate) int {
		return slices.Compare(a.version, b.version)
	})
	return best.dir, nil
}

// requiredRuntime finds the run script of the Steam Linux Runtime that the
// Proton's tool manifest requires, in any Steam library, as Steam does before
// it starts the tool. A Proton whose manifest names none runs on the host.
func (p *Proton) requiredRuntime() (string, error) {
	// Read the required runtime app.
	manifest, err := os.ReadFile(filepath.Join(p.Dir, "toolmanifest.vdf"))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", errors.Wrap(err, "read Proton's tool manifest")
	}
	app := requireTool.FindSubmatch(manifest)
	if app == nil {
		return "", nil
	}

	// Find its installation through its app manifest.
	for _, library := range p.steam.Libraries {
		installed, err := os.ReadFile(filepath.Join(library, "steamapps", "appmanifest_"+string(app[1])+".acf"))
		if err != nil {
			continue
		}
		name := installDir.FindSubmatch(installed)
		if name == nil {
			continue
		}
		run := filepath.Join(library, "steamapps", "common", string(name[1]), "run")
		if info, err := os.Stat(run); err == nil && info.Mode().IsRegular() {
			return run, nil
		}
	}
	return "", errors.Errorf("cannot find the Steam Linux Runtime Proton needs (app %s); launch Deadlock through Steam once", app[1])
}

// protonVersion parses a release name such as "11.0", ignoring a suffix such
// as " (Beta)".
func protonVersion(name string) ([]int, bool) {
	name, _, _ = strings.Cut(name, " ")
	var version []int
	for part := range strings.SplitSeq(name, ".") {
		number, err := strconv.Atoi(part)
		if err != nil {
			return nil, false
		}
		version = append(version, number)
	}
	return version, true
}

// prefixSteamClient is the Steam client library Proton copies into a prefix as
// the last step of setting it up. The host loads it to reach Steam.
const prefixSteamClient = "pfx/drive_c/Program Files (x86)/Steam/steamclient64.dll"

// Prepare sets the prefix up unless it is complete. Proton sets a prefix up
// for every verb except runinprefix; getcompatpath does so and exits. A prefix
// whose setup stopped early, or that another tool created without Steam's
// files, has pfx but lacks the Steam client, so completeness is judged by that
// library. Proton's setup completes an existing prefix without resetting it.
func (p *Proton) Prepare(ctx context.Context) error {
	// Keep a complete prefix.
	if _, err := os.Stat(filepath.Join(p.Prefix, prefixSteamClient)); err == nil {
		return nil
	}

	// Create or complete it with getcompatpath.
	if err := os.MkdirAll(p.Prefix, 0o755); err != nil {
		return errors.Wrap(err, "create the Proton prefix")
	}
	cmd := p.script(ctx, "getcompatpath", "/")
	cmd.WaitDelay = time.Second
	output, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		p.Kill()
		return context.Canceled
	}
	return errors.Wrapf(err, "set up the Proton prefix: %s", output)
}

// Command returns a command that runs the Windows program at path in the
// prefix. runinprefix starts it directly; run would wrap it in Proton's
// steam.exe, which leaves its console output silent.
func (p *Proton) Command(ctx context.Context, path string, arguments ...string) *exec.Cmd {
	return p.script(ctx, append([]string{"runinprefix", path}, arguments...)...)
}

// KillHost ends the host that dials control, with the processes that run it:
// the proton script, its runtime's container and Wine's loader, each of which
// has the host's arguments among its own. Every session's host shares the
// prefix, so Wine's own processes keep running for the others, and exit by
// themselves once no host is left.
func (p *Proton) KillHost(control string) {
	if control == "" {
		p.Kill()
		return
	}
	for range 50 {
		processes := withArguments("/proc", "--control", control)
		if len(processes) == 0 {
			return
		}
		for _, id := range processes {
			if process, err := os.FindProcess(id); err == nil {
				_ = process.Kill()
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// withArguments returns the processes listed in proc, Linux's process folder,
// whose command lines hold flag followed by value.
func withArguments(proc, flag, value string) []int {
	entries, _ := os.ReadDir(proc)
	var found []int
	for _, entry := range entries {
		id, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		line, err := os.ReadFile(filepath.Join(proc, entry.Name(), "cmdline"))
		if err != nil {
			continue
		}
		arguments := strings.Split(string(line), "\x00")
		for i := 1; i < len(arguments); i++ {
			if arguments[i-1] == flag && arguments[i] == value {
				found = append(found, id)
				break
			}
		}
	}
	return found
}

// Kill ends every process in the prefix.
func (p *Proton) Kill() {
	cmd := exec.Command(filepath.Join(p.Dir, "files", "bin", "wineserver"), "-k")
	cmd.Env = append(os.Environ(), "WINEPREFIX="+filepath.Join(p.Prefix, "pfx"))
	_ = cmd.Run()
}

// script returns a command that runs the proton script with arguments, inside
// the runtime it requires, whose container supplies the libraries its Wine
// loads, such as the 32-bit loader a host may lack. The end of ctx kills every
// process the script started.
func (p *Proton) script(ctx context.Context, arguments ...string) *exec.Cmd {
	// Run the script in its runtime.
	command := append([]string{filepath.Join(p.Dir, "proton")}, arguments...)
	if p.Runtime != "" {
		command = append([]string{p.Runtime, "--"}, command...)
	}

	// Name the game and the prefix as Steam does, and end the script whole.
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	cmd.SysProcAttr = ownGroup()
	cmd.Cancel = func() error {
		killGroup(cmd.Process)
		return nil
	}
	cmd.Env = append(os.Environ(),
		"STEAM_COMPAT_CLIENT_INSTALL_PATH="+p.steam.Root,
		"STEAM_COMPAT_DATA_PATH="+p.Prefix,
		"STEAM_COMPAT_APP_ID="+DeadlockAppID,
		"SteamAppId="+DeadlockAppID,
		"SteamGameId="+DeadlockAppID,
		"WINEDEBUG=-all",
	)
	return cmd
}

// WindowsPath names an absolute Linux path as Wine's Z: drive sees it.
func WindowsPath(path string) string {
	return `Z:` + strings.ReplaceAll(path, "/", `\`)
}
