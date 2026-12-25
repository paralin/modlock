package session

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"github.com/paralin/modlock/session/host"
	"github.com/paralin/modlock/session/internal/steamclient"
	"github.com/paralin/modlock/source2/vconsole"
	"github.com/pkg/errors"
)

// ErrNoGame marks the errors that mean this computer cannot run a Deadlock
// server: the system is not Windows or Linux, or Steam or the game is missing.
var ErrNoGame = errors.New("this computer cannot run Deadlock")

// noGameError is an error that means the game cannot run here.
type noGameError struct {
	// error is the cause, whose message the error keeps.
	error
}

// noGame marks err with ErrNoGame.
func noGame(err error) error {
	return &noGameError{err}
}

// Is matches ErrNoGame.
func (e *noGameError) Is(target error) bool {
	return target == ErrNoGame
}

// Unwrap returns the cause.
func (e *noGameError) Unwrap() error {
	return e.error
}

// libraryPath matches one library's path in libraryfolders.vdf.
var libraryPath = regexp.MustCompile(`"path"\s+"((?:[^"\\]|\\.)*)"`)

// loginUser matches one account's Steam ID and settings in loginusers.vdf.
var loginUser = regexp.MustCompile(`"(\d+)"\s*\{([^}]*)\}`)

// mostRecent matches the setting older Steam clients used to mark the account
// signed in last.
var mostRecent = regexp.MustCompile(`"MostRecent"\s+"1"`)

// loginTime matches an account's last sign-in, in Unix seconds.
var loginTime = regexp.MustCompile(`"[Tt]imestamp"\s+"(\d+)"`)

// Steam is the local Steam installation: the client that launches games and
// the libraries they are installed in.
type Steam struct {
	// Root is the Steam installation directory.
	Root string
	// Libraries lists every library directory, Root first.
	Libraries []string
}

// FindSteam locates the Steam installation and reads its library folders.
func FindSteam() (*Steam, error) {
	// Find the client.
	root := steamclient.Find()
	if root == "" {
		return nil, errors.New("cannot find Steam; install Steam and Deadlock first")
	}

	// Add the libraries Steam lists, each once.
	steam := &Steam{Root: root, Libraries: []string{root}}
	folders, err := os.ReadFile(filepath.Join(root, "steamapps", "libraryfolders.vdf"))
	if err != nil {
		return steam, nil
	}
	for _, match := range libraryPath.FindAllSubmatch(folders, -1) {
		library := filepath.Clean(strings.ReplaceAll(string(match[1]), `\\`, `\`))
		if !sameDirectory(library, root) {
			steam.Libraries = append(steam.Libraries, library)
		}
	}
	return steam, nil
}

// App returns the installation directory of the app installed as name, such
// as "Deadlock", in the first library that has it.
func (s *Steam) App(name string) (string, bool) {
	for _, library := range s.Libraries {
		dir := filepath.Join(library, "steamapps", "common", name)
		if _, err := os.Stat(dir); err == nil {
			return dir, true
		}
	}
	return "", false
}

// Deadlock returns the Deadlock installation directory: DEADLOCK_DIR, or the
// one in the Steam libraries.
func (s *Steam) Deadlock() (string, error) {
	if dir := os.Getenv("DEADLOCK_DIR"); dir != "" {
		return dir, nil
	}
	dir, ok := s.App("Deadlock")
	if !ok {
		return "", errors.New("cannot find Deadlock in the Steam libraries; set DEADLOCK_DIR")
	}
	return dir, nil
}

// Account returns the Steam ID of the account signed in to Steam last, or zero
// when Steam names none. An account marked MostRecent wins; current clients no
// longer write the mark, so otherwise the account with the latest sign-in
// time does.
func (s *Steam) Account() uint64 {
	users, err := os.ReadFile(filepath.Join(s.Root, "config", "loginusers.vdf"))
	if err != nil {
		return 0
	}
	return lastAccount(users)
}

// lastAccount returns the Steam ID of the account loginusers.vdf names as
// signed in last, or zero when it names none.
func lastAccount(users []byte) uint64 {
	var account, latest uint64
	for _, match := range loginUser.FindAllSubmatch(users, -1) {
		id, err := strconv.ParseUint(string(match[1]), 10, 64)
		if err != nil {
			continue
		}
		if mostRecent.Match(match[2]) {
			return id
		}
		if at := loginTime.FindSubmatch(match[2]); at != nil {
			if t, _ := strconv.ParseUint(string(at[1]), 10, 64); t > latest {
				account, latest = id, t
			}
		}
	}
	return account
}

// LaunchDeadlock starts Deadlock through the running Steam client with the
// given launch options, such as +connect. It returns once Steam took the
// request; the game keeps running on its own.
func (s *Steam) LaunchDeadlock(ctx context.Context, options ...string) error {
	// Ask Steam to launch the game, reaping the client command in the background.
	command := append(steamclient.Command(s.Root), "-applaunch", host.DeadlockAppID)
	cmd := exec.CommandContext(ctx, command[0], append(command[1:], options...)...)
	if err := cmd.Start(); err != nil {
		return errors.Wrap(err, "start Steam")
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// JoinOptions returns the options that launch the Deadlock client into the
// server at address, with more before the ones that join. They keep the client
// secure, so the player can still queue for a match.
func JoinOptions(address string, more ...string) []string {
	return append(append([]string{"-console", "-condebug"}, more...), "+connect", address)
}

// clientOptions returns the options that launch the Deadlock client into the
// session's server, and the port of its console, or zero without one. Only a
// session that asks for the console launches the client insecure, which keeps
// the player out of matchmaking until they restart the game.
func clientOptions(config Config) ([]string, int, error) {
	// Join the session's server.
	address := "127.0.0.1:" + strconv.Itoa(int(config.Host.Port))
	if !config.VConsole {
		return JoinOptions(address), 0, nil
	}

	// Open the game's console.
	port := config.VConsolePort
	if port == 0 {
		var err error
		if port, err = vconsole.FreePort(); err != nil {
			return nil, 0, err
		}
	}
	return JoinOptions(address, vconsole.Options(port)...), port, nil
}

// findGame finds a system that runs the host, Steam and the game, or returns
// an error marked ErrNoGame.
func findGame() (*Steam, *host.Game, error) {
	// Only Windows, or Linux through Proton, runs the host.
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		return nil, nil, noGame(errors.New("Deadlock servers run on Windows, or on Linux through Proton"))
	}

	// Find Steam and the game it installed.
	steam, err := FindSteam()
	if err != nil {
		return nil, nil, noGame(err)
	}
	dir, err := steam.Deadlock()
	if err != nil {
		return nil, nil, noGame(err)
	}
	return steam, &host.Game{Dir: dir, Steam: steam.Root, Libraries: steam.Libraries}, nil
}

// sameDirectory reports whether a and b name the same directory.
func sameDirectory(a, b string) bool {
	left, err := os.Stat(a)
	if err != nil {
		return false
	}
	right, err := os.Stat(b)
	return err == nil && os.SameFile(left, right)
}
