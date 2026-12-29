// Package build builds the mod project a command names.
package build

import (
	"context"
	"os"
	"path/filepath"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/game"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/session/host"
)

// Command checks and builds a mod project.
func Command(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:      "build",
		Usage:     "check the mod and write the built mod to its build directory",
		ArgsUsage: "[DIRECTORY]",
		Description: "A script mod builds for QuickJS, which takes a moment. When its mod.json sets\n" +
			"\"runtime\": \"RUNTIME_WASM\", publish compiles it to WebAssembly with BloodJS instead, and otherwise\n" +
			"bundles and minifies it with Rolldown; --release builds that way here, to check the\n" +
			"published build. The minified bundle builds only when it behaves as the plain\n" +
			"bundle does over a sandbox session. A WebAssembly build ships only when it behaves\n" +
			"as the QuickJS bundle does over the same session; otherwise the build names the\n" +
			"first difference and ships the bundle.",
		Flags: []cli.Flag{ReleaseFlag},
		Action: func(c *cli.Context) error {
			// Open and build the project.
			opened, err := Open(c)
			if err != nil {
				return err
			}
			if err := Project(c.Context, out, opened, Mode(c)); err != nil {
				return err
			}

			// Name the result.
			out.Note("built", opened.Output())
			return nil
		},
	}
}

// Project builds opened in mode, reporting the build's start and
// result. Tool output goes to standard error.
func Project(ctx context.Context, out *output.Printer, opened *project.Project, mode project.Mode) error {
	// Build with the installed game's files, so the project's style sheets
	// record the stock images they name.
	out.Building(opened.Dir)
	if opened.Stock == nil {
		opened.Stock = game.Stock()
	}

	// Check a release on the host's interpreter where none can be built.
	if opened.Interpreters == nil {
		opened.Interpreters = func(ctx context.Context) (string, error) {
			executable, err := host.Find(ctx, out.Version)
			return filepath.Dir(executable), err
		}
	}
	err := opened.Build(ctx, os.Stderr, mode)
	out.Built(opened.Dir, err)
	return err
}

// ReleaseFlag asks build, dev and play for the build publish makes.
var ReleaseFlag = &cli.BoolFlag{
	Name:  "release",
	Usage: "build the mod as publish does: minified with Rolldown, or to WebAssembly with BloodJS when its mod.json asks for RUNTIME_WASM",
}

// Mode is the build a command's --release flag asks for: a script mod
// bundles for QuickJS with esbuild, which builds in a moment, unless it asks
// for the build players run.
func Mode(c *cli.Context) project.Mode {
	if c.Bool("release") {
		return project.Release
	}
	return project.Dev
}

// Open opens the project named by the first argument, or the current
// directory.
func Open(c *cli.Context) (*project.Project, error) {
	dir := c.Args().First()
	if dir == "" {
		dir = "."
	}
	return project.Open(dir)
}
