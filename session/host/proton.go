package host

import (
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

// proton is a Steam Proton installation paired with modlock-host's dedicated
// Wine prefix. The CLI uses its own prefix rather than sharing the game's,
// because Steam runs the client under its own Proton whose wineserver would
// block waiting for the host to exit.
type proton struct {
	// dir is the Proton installation directory.
	dir string
	// prefix is the compatibility data directory of the host's prefix.
	prefix string
	// runtime is the run script of the Steam Linux Runtime the Proton
	// requires, or empty for a Proton that runs on the host.
	runtime string
	// steam is the Steam installation Proton runs under.
	steam string
}

// findProton returns MODLOCK_PROTON when set, else the newest numbered Proton
// in the game's Steam libraries, else Proton Experimental.
func findProton(game *Game) (*proton, error) {
	// Place the prefix in the user cache.
	cache, err := os.UserCacheDir()
	if err != nil {
		return nil, errors.Wrap(err, "locate the cache directory")
	}
	found := &proton{prefix: filepath.Join(cache, "modlock", "proton"), steam: game.Steam}

	// Take the configured Proton, else the newest installed, and the runtime
	// it requires.
	found.dir = os.Getenv("MODLOCK_PROTON")
	if found.dir == "" {
		if found.dir, err = newestProton(game.Libraries); err != nil {
			return nil, err
		}
	}
	if found.runtime, err = requiredRuntime(found.dir, game.Libraries); err != nil {
		return nil, err
	}
	return found, nil
}

// newestProton returns the newest numbered Proton in the Steam libraries,
// else Proton Experimental.
func newestProton(libraries []string) (string, error) {
	// Rank the installed Protons by version.
	type candidate struct {
		dir     string
		version []int
	}
	var candidates []candidate
	for _, library := range libraries {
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
// tool manifest of the Proton at dir requires, in any Steam library, as Steam
// does before it starts the tool. A Proton whose manifest names none runs on
// the host.
func requiredRuntime(dir string, libraries []string) (string, error) {
	// Read the required runtime app.
	manifest, err := os.ReadFile(filepath.Join(dir, "toolmanifest.vdf"))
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
	for _, library := range libraries {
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

// prepare sets the prefix up unless it is complete. Proton sets a prefix up
// for every verb except runinprefix; getcompatpath does so and exits. A prefix
// whose setup stopped early, or that another tool created without Steam's
// files, has pfx but lacks the Steam client, so completeness is judged by that
// library. Proton's setup completes an existing prefix without resetting it. A
// session stopped meanwhile waits for the setup to finish.
func (p *proton) prepare() error {
	// Keep a complete prefix.
	if _, err := os.Stat(filepath.Join(p.prefix, prefixSteamClient)); err == nil {
		return nil
	}

	// Create or complete it with getcompatpath.
	if err := os.MkdirAll(p.prefix, 0o755); err != nil {
		return errors.Wrap(err, "create the Proton prefix")
	}
	cmd := p.script("getcompatpath", "/")
	if output, err := cmd.CombinedOutput(); err != nil {
		return errors.Wrapf(err, "set up the Proton prefix: %s", output)
	}
	return nil
}

// command returns a command that runs the Windows program at path in the
// prefix. runinprefix starts it directly; run would wrap it in Proton's
// steam.exe, which leaves its console output silent.
func (p *proton) command(path string, arguments ...string) *exec.Cmd {
	return p.script(append([]string{"runinprefix", path}, arguments...)...)
}

// killPause is how long kill waits before it looks again for a process that
// started or exited while it read the list.
const killPause = 20 * time.Millisecond

// unwindWait bounds how long kill lets the processes around an ended host exit
// by themselves. The runtime's helper stays while Wine's server, which it may
// have started, serves another session, so kill ends it after that.
const unwindWait = 2 * time.Second

// kill ends the host that dials control, with the processes that run it: the
// proton script, its runtime's container and Wine's loader, each of which has
// the host's arguments among its own. Every session's host shares the prefix,
// so Wine's own processes keep running for the others, and exit by themselves
// once no host is left.
//
// The host goes first. The runtime's helper ends what is left in the container
// once its command exits, while a helper that is killed can leave one of Wine's
// processes asleep for good.
func (p *proton) kill(control string) {
	// End the host, then let the rest exit.
	if killAll(control, isHost) != 0 {
		for deadline := time.Now().Add(unwindWait); time.Now().Before(deadline); {
			if len(withArguments("/proc", "--control", control)) == 0 {
				return
			}
			time.Sleep(killPause)
		}
	}

	// Kill what is left, with any process that starts meanwhile.
	for range 50 {
		if killAll(control, nil) == 0 {
			return
		}
		time.Sleep(killPause)
	}
}

// killAll kills the processes that run the host at control and that match
// accepts, or all of them when match is nil, and returns how many it found.
func killAll(control string, match func(id int) bool) int {
	count := 0
	for _, id := range withArguments("/proc", "--control", control) {
		if match != nil && !match(id) {
			continue
		}
		count++
		if process, err := os.FindProcess(id); err == nil {
			_ = process.Kill()
		}
	}
	return count
}

// isHost reports whether process id is modlock-host itself, which Wine names by
// its Windows path in the first argument. The process's own name does not say
// so, because the game renames its main thread.
func isHost(id int) bool {
	line, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(id), "cmdline"))
	program, _, _ := strings.Cut(string(line), "\x00")
	return err == nil && strings.HasSuffix(program, `\modlock-host.exe`)
}

// withArguments returns the processes listed in proc, Linux's process folder,
// whose command lines hold flag followed by value.
func withArguments(proc, flag, value string) []int {
	// Read each process's command line, whose arguments each end in a zero
	// byte. A process that has exited has none.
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

		// Match the pair as whole arguments.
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

// script returns a command that runs the proton script with arguments, inside
// the runtime it requires, whose container supplies the libraries its Wine
// loads, such as the 32-bit loader a host may lack.
func (p *proton) script(arguments ...string) *exec.Cmd {
	// Run the script in its runtime.
	command := append([]string{filepath.Join(p.dir, "proton")}, arguments...)
	if p.runtime != "" {
		command = append([]string{p.runtime, "--"}, command...)
	}

	// Name the game and the prefix as Steam does.
	cmd := exec.Command(command[0], command[1:]...)
	cmd.Env = append(os.Environ(),
		"STEAM_COMPAT_CLIENT_INSTALL_PATH="+p.steam,
		"STEAM_COMPAT_DATA_PATH="+p.prefix,
		"STEAM_COMPAT_APP_ID="+DeadlockAppID,
		"SteamAppId="+DeadlockAppID,
		"SteamGameId="+DeadlockAppID,
		"WINEDEBUG=-all",
	)
	return cmd
}

// windowsPath names an absolute Linux path as Wine's Z: drive sees it.
func windowsPath(path string) string {
	return `Z:` + strings.ReplaceAll(path, "/", `\`)
}
