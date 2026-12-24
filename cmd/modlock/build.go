package main

import (
	"context"
	"os"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/game"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/project"
)

// buildCommand checks and builds a mod project.
func buildCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:      "build",
		Usage:     "check the mod and write the built mod to its build directory",
		ArgsUsage: "[DIRECTORY]",
		Description: "A script mod builds for QuickJS, which takes a moment. When its mod.json sets\n" +
			"\"runtime\": \"RUNTIME_WASM\", publish compiles it with scriptc instead, and otherwise\n" +
			"bundles and minifies it with Rolldown; --release builds that way here, to check the\n" +
			"published build. A WebAssembly build ships only when it behaves as the QuickJS\n" +
			"bundle does over a sandbox session; otherwise the build names the first difference\n" +
			"and ships the bundle.",
		Flags: []cli.Flag{releaseFlag},
		Action: func(c *cli.Context) error {
			// Open and build the project.
			opened, err := openProject(c)
			if err != nil {
				return err
			}
			if err := buildProject(c.Context, out, opened, buildMode(c)); err != nil {
				return err
			}

			// Name the result.
			out.Note("built", opened.Output())
			return nil
		},
	}
}

// buildProject builds the project in mode, reporting the build's start and
// result. Tool output goes to standard error.
func buildProject(ctx context.Context, out *output.Printer, opened *project.Project, mode project.Mode) error {
	// Build with the installed game's files, so the project's style sheets
	// record the stock images they name.
	out.Building(opened.Dir)
	if opened.Stock == nil {
		opened.Stock = game.Stock()
	}
	err := opened.Build(ctx, os.Stderr, mode)
	out.Built(opened.Dir, err)
	return err
}

// releaseFlag asks build, dev and play for the build publish makes.
var releaseFlag = &cli.BoolFlag{
	Name:  "release",
	Usage: "build the mod as publish does: minified with Rolldown, or with scriptc when its mod.json asks for RUNTIME_WASM",
}

// buildMode is the build a command's --release flag asks for: a script mod
// bundles for QuickJS with esbuild, which builds in a moment, unless it asks
// for the build players run.
func buildMode(c *cli.Context) project.Mode {
	if c.Bool("release") {
		return project.Release
	}
	return project.Dev
}

// openProject opens the project named by the first argument, or the current
// directory.
func openProject(c *cli.Context) (*project.Project, error) {
	dir := c.Args().First()
	if dir == "" {
		dir = "."
	}
	return project.Open(dir)
}
