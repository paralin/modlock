package selfupdate

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/paralin/modlock/internal/fetch"
	"github.com/pkg/errors"
)

// repository is the address the source build clones.
const repository = "https://github.com/paralin/modlock"

// sourceTools are the programs a source build runs, each with what it does.
var sourceTools = [][2]string{
	{"git", "fetches the source"},
	{"go", "builds the command line"},
	{"zig", "compiles the game server for Windows"},
	{"cmake", "configures the game server's build"},
	{"ninja", "runs the game server's build"},
}

// checkout is the source a build runs its tools in.
type checkout struct {
	// dir is the source's directory.
	dir string
	// output receives what the tools print.
	output io.Writer
}

// Build builds the newest commit of the master branch on this computer and
// replaces the executable at exe with it, writing the tools' output to
// output. It keeps the source and the build in the user cache, so a later
// build compiles only what changed, and installs the game server it builds
// where a session looks for that version's. It returns the version built,
// which is the one the master channel gives the same commit.
func Build(ctx context.Context, exe string, output io.Writer) (string, error) {
	// Fetch the newest source into the cache.
	if err := requireTools(); err != nil {
		return "", err
	}
	dir, err := fetch.Cache("source")
	if err != nil {
		return "", err
	}
	source := &checkout{dir: dir, output: output}
	version, err := source.update(ctx)
	if err != nil {
		return "", err
	}

	// Build the game server into this version's place in the cache, unless
	// it is there already.
	host, err := fetch.Cache("host", version)
	if err != nil {
		return "", err
	}
	if err := fetch.Install(host, func(staging string) error { return source.buildHost(ctx, staging) }); err != nil {
		return "", err
	}

	// Build the library the command line embeds, then the command line.
	if err := source.run(ctx, "go", "run", "-tags=library", "./cmd/modlock-gen", "library"); err != nil {
		return "", err
	}
	staged := stagedFile(exe)
	defer os.Remove(staged)
	if err := source.run(ctx, "go", "build", "-trimpath", "-ldflags", "-X main.Version="+version, "-o", staged, "./cmd/modlock"); err != nil {
		return "", err
	}
	return version, swap(staged, exe)
}

// requireTools returns an error that names every tool missing from the PATH.
func requireTools() error {
	// Look for each tool, so the error names them all at once.
	var missing []string
	for _, tool := range sourceTools {
		if _, err := exec.LookPath(tool[0]); err != nil {
			missing = append(missing, tool[0]+" ("+tool[1]+")")
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return errors.Errorf("a source build needs %s on the PATH; modlock update --channel master installs the same build without them", strings.Join(missing, ", "))
}

// run runs a tool in the source, for a program without cgo.
func (c *checkout) run(ctx context.Context, name string, args ...string) error {
	// Name the whole command in an error.
	command := exec.CommandContext(ctx, name, args...)
	command.Dir = c.dir
	command.Stdout, command.Stderr = c.output, c.output
	command.Env = append(os.Environ(), "CGO_ENABLED=0")
	return errors.Wrapf(command.Run(), "%s %s", name, strings.Join(args, " "))
}

// update checks out the newest commit of the master branch, over whatever the
// directory held, and returns its version.
func (c *checkout) update(ctx context.Context) (string, error) {
	// Make the repository the first time.
	if _, err := os.Stat(filepath.Join(c.dir, ".git")); err != nil {
		if err := os.MkdirAll(c.dir, 0o755); err != nil {
			return "", errors.Wrap(err, "make the source directory")
		}
		if err := c.run(ctx, "git", "init", "--quiet"); err != nil {
			return "", err
		}
	}

	// Fetch only that commit.
	if err := c.run(ctx, "git", "fetch", "--depth", "1", repository, "master"); err != nil {
		return "", err
	}
	if err := c.run(ctx, "git", "checkout", "--quiet", "--force", "--detach", "FETCH_HEAD"); err != nil {
		return "", err
	}

	// Name the version after it.
	head := exec.CommandContext(ctx, "git", "rev-parse", "HEAD")
	head.Dir = c.dir
	commit, err := head.Output()
	if err != nil {
		return "", errors.Wrap(err, "read the source's commit")
	}
	return fetch.MasterVersion(strings.TrimSpace(string(commit))), nil
}

// buildHost builds the game server and moves its programs to staging.
func (c *checkout) buildHost(ctx context.Context, staging string) error {
	// Configure and build it for Windows with Zig, on half the cores.
	if err := c.run(ctx, "go", "mod", "download", "github.com/aperturerobotics/protobuf", "github.com/aperturerobotics/abseil-cpp"); err != nil {
		return err
	}
	if err := c.run(ctx, "cmake", "-S", ".", "-B", "build-host", "-G", "Ninja", "-DCMAKE_BUILD_TYPE=Release",
		"-DCMAKE_TOOLCHAIN_FILE="+filepath.Join(c.dir, "cmake", "zig-windows.cmake"), "-DBUILD_TESTING=OFF"); err != nil {
		return err
	}
	if err := c.run(ctx, "cmake", "--build", "build-host", "--parallel", strconv.Itoa(max(runtime.NumCPU()/2, 1))); err != nil {
		return err
	}

	// Keep the installed programs, which are what a release ships.
	sdk := staging + ".sdk"
	if err := c.run(ctx, "cmake", "--install", "build-host", "--prefix", sdk); err != nil {
		return err
	}
	return errors.Wrap(os.Rename(filepath.Join(sdk, "bin"), staging), "install the game server")
}
