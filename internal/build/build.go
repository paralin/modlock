// Package build builds a mod project for a command and reports the build.
package build

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/source2/vpk"
	"github.com/pkg/errors"
)

// Project builds opened in mode, reporting the build's start and result to
// send and writing the tools' output to output.
func Project(ctx context.Context, opened *project.Project, mode project.Mode, output io.Writer, send report.Func) error {
	// Build with the installed game's files, so the project's style sheets
	// record the stock images they name.
	send(report.Event(&cli.Event{Body: &cli.Event_Building{Building: &cli.Building{Dir: opened.Dir}}}))
	if opened.Stock == nil {
		opened.Stock = StockFiles()
	}
	if opened.Interpreters == nil {
		opened.Interpreters = func(ctx context.Context) (string, error) {
			executable, err := session.FindHost(ctx, "")
			return filepath.Dir(executable), err
		}
	}
	err := opened.Build(ctx, output, mode)

	// Describe the result and locate each problem.
	built := &cli.Built{Dir: opened.Dir, Ok: err == nil}
	if err != nil {
		built.Error = err.Error()
	}
	var failed *project.CheckError
	if errors.As(err, &failed) {
		built.Diagnostics = failed.Diagnostics
	}
	send(report.Event(&cli.Event{Body: &cli.Event_Built{Built: built}}))
	return err
}

// StockFiles returns a reader of the installed game's archive, or nil when no
// Deadlock install is found. The archive opens once per process.
var StockFiles = sync.OnceValue(func() func(name string) ([]byte, error) {
	// Find the install and open its archive.
	dir, err := GameDir()
	if err != nil {
		return nil
	}
	archive, err := vpk.OpenArchive(filepath.Join(dir, "game", "citadel", "pak01_dir.vpk"))
	if err != nil {
		return nil
	}
	return archive.ReadFile
})

// GameDir returns the Deadlock install directory: DEADLOCK_DIR, or the one in
// the Steam libraries.
func GameDir() (string, error) {
	// Take the directory the environment names, or Steam's.
	if dir := os.Getenv("DEADLOCK_DIR"); dir != "" {
		return dir, nil
	}
	steam, err := session.FindSteam()
	if err != nil {
		return "", err
	}
	return steam.Deadlock()
}
