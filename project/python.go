package project

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"path"
	"slices"

	"github.com/paralin/modlock/project/internal/diagnostic"
	"github.com/paralin/modlock/project/internal/starter"
	"github.com/paralin/modlock/python"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// buildPython type checks a Python project and zips its sources with the
// library for the Python runtime.
func (p *Project) buildPython(ctx context.Context, output io.Writer) error {
	// Install the library and the checker, then gather the sources.
	if err := installTree(p.Dir, python.Library); err != nil {
		return err
	}
	if err := starter.RefreshPythonConfig(p.Dir); err != nil {
		return err
	}
	node, pyright, err := python.Checker(ctx)
	if err != nil {
		return err
	}
	sources, err := sourceFiles(p.Dir, ".py")
	if err != nil {
		return err
	}
	if !slices.Contains(sources, "main.py") {
		return errors.New("the project has no main.py")
	}

	// Check the types, locating each error.
	var report bytes.Buffer
	check := exec.CommandContext(ctx, node, pyright, "--outputjson")
	check.Dir = p.Dir
	check.Stdout = &report
	check.Stderr = output
	err = check.Run()

	// Print each problem where an editor's terminal links it.
	diagnostics := diagnostic.Pyright(report.Bytes())
	unannotated := false
	for _, d := range diagnostics {
		fmt.Fprintf(output, "%s:%d:%d: %s (%s)\n", d.GetFile(), d.GetLine(), d.GetColumn(), d.GetMessage(), d.GetCode())
		unannotated = unannotated || d.GetCode() == "reportMissingParameterType"
	}

	// Python reads a handler's parameter types from its own annotations and
	// not from its decorator, so say what to write.
	if unannotated {
		fmt.Fprintln(output, "give each parameter its type, such as def frame(event: modlock.FrameEvent) -> None; each decorator's documentation shows its handler")
	}
	if err != nil {
		return &CheckError{Err: errTypes, Diagnostics: diagnostics}
	}

	// Zip the sources with the library's package; the runtime builds in its
	// bridge, so the stub stays out.
	return p.writeSources(wasm.Manifest_RUNTIME_PYTHON, sources, python.Library, func(name string) string {
		if path.Ext(name) != ".py" {
			return ""
		}
		return name
	})
}
