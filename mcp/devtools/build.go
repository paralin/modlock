package devtools

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/paralin/modlock/mcp"
	"github.com/paralin/modlock/project"
	"github.com/pkg/errors"
)

// maxBuildOutput is the most of a build's output a result carries, from its
// end.
const maxBuildOutput = 16 << 10

// openProject opens the project in dir, or the default one.
func (t *Tools) openProject(dir string) (*project.Project, error) {
	opened, err := project.Open(cmp.Or(dir, t.config.Project))
	if err != nil {
		return nil, err
	}
	opened.Stock = t.config.Stock
	return opened, nil
}

// problem is one mistake a build found.
type problem struct {
	// File is the source file, relative to the project.
	File string `json:"file"`
	// Line counts from one, or is zero when it is not known.
	Line uint32 `json:"line,omitempty"`
	// Column counts from one, or is zero when it is not known.
	Column uint32 `json:"column,omitempty"`
	// Message says what is wrong.
	Message string `json:"message"`
	// Source is the tool that found it.
	Source string `json:"source,omitempty"`
	// Code is the tool's name for the kind of mistake.
	Code string `json:"code,omitempty"`
}

// buildError is a build that failed.
type buildError struct {
	// err is why it failed.
	err error
	// output is what the build's tools printed.
	output []byte
}

// Error describes the failure, its problems and the end of the tools' output.
func (e *buildError) Error() string {
	// Name each problem as JSON, for a file and line to open.
	text := "the build failed: " + e.err.Error()
	var checked *project.CheckError
	if errors.As(e.err, &checked) {
		for _, found := range checked.Diagnostics {
			line, _ := json.Marshal(problem{
				File: found.GetFile(), Line: found.GetLine(), Column: found.GetColumn(),
				Message: found.GetMessage(), Source: found.GetSource(), Code: found.GetCode(),
			})
			text += "\n" + string(line)
		}
		if len(checked.Diagnostics) != 0 {
			return text
		}
	}

	// Without located problems, the output says what went wrong.
	if output := strings.TrimSpace(string(e.output[max(0, len(e.output)-maxBuildOutput):])); output != "" {
		text += "\n" + output
	}
	return text
}

// build builds the project, for release as players run it.
func build(ctx context.Context, opened *project.Project, release bool) error {
	// Choose how to build.
	mode := project.Dev
	if release {
		mode = project.Release
	}

	// Keep what the tools print for a failure.
	var output bytes.Buffer
	if err := opened.Build(ctx, &output, mode); err != nil {
		return &buildError{err: err, output: output.Bytes()}
	}
	return nil
}

// buildArgs are mod_build's arguments.
type buildArgs struct {
	// Project is the project's directory, or empty for the one the tools were
	// started for.
	Project string `json:"project,omitempty" doc:"The project's directory. Default: the directory this server was started for."`
	// Release builds as publishing does.
	Release bool `json:"release,omitempty" doc:"Build as modlock publish does, which is slower."`
}

// modBuild builds a project.
func (t *Tools) modBuild(ctx context.Context, args buildArgs) (*mcp.Result, error) {
	// Take the turn, since two builds of a project write the same files.
	end, err := t.server.take(ctx)
	if err != nil {
		return nil, err
	}
	defer end()

	// Build it.
	opened, err := t.openProject(args.Project)
	if err != nil {
		return nil, err
	}
	if err := build(ctx, opened, args.Release); err != nil {
		return nil, err
	}
	return mcp.JSON(map[string]any{"mod": opened.Manifest.GetSlug(), "built": opened.Output()})
}

// reloadArgs are mod_reload's arguments.
type reloadArgs struct {
	// Release builds as publishing does.
	Release bool `json:"release,omitempty" doc:"Build as modlock publish does, which is slower."`
}

// reloadWait is how long a reload may take.
const reloadWait = time.Minute

// modReload builds the running project and reloads it.
func (t *Tools) modReload(ctx context.Context, args reloadArgs) (*mcp.Result, error) {
	// Open the project again, since its manifest may have changed too.
	r, end, err := t.server.act(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	opened, err := t.openProject(r.project.Dir)
	if err != nil {
		return nil, err
	}
	slug := opened.Manifest.GetSlug()
	if running := r.project.Manifest.GetSlug(); slug != running {
		return nil, errors.Errorf("the mod's slug changed from %s to %s; start it with dev_stop and dev_start", running, slug)
	}

	// Build it and reload it.
	if err := build(ctx, opened, args.Release); err != nil {
		return nil, err
	}
	after := t.journal.sequence()
	limited, done, err := r.reload(ctx, opened.Output(), reloadWait)
	if err != nil {
		return nil, err
	}
	defer done()
	stop := context.AfterFunc(t.ctx, done)
	defer stop()

	// Wait for the server to say how that went.
	entries, _ := t.journal.await(limited, 1, after, func(e *entry) bool {
		return e.mod == slug && (e.kind == "started" || e.kind == "failed")
	})
	switch {
	case len(entries) == 0 && r.ended():
		return nil, errors.New("the dev server stopped during the reload")
	case len(entries) == 0:
		return nil, errors.New("the server did not say within a minute whether the mod reloaded; look at mod_log")
	case entries[0].kind == "failed":
		return nil, errors.Errorf("%s did not reload: %s", slug, entries[0].text)
	}
	return mcp.Text(slug + " reloaded; its log continues after sequence " + strconv.FormatUint(after, 10)), nil
}
