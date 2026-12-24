// Package release builds and checks a mod project and publishes it.
package release

import (
	"context"
	"io"
	"os"

	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/internal/build"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// The places a release goes to.
const (
	// ToHyperline uploads it to the publishing service.
	ToHyperline = "hyperline"
	// ToArchive writes a zip that players unpack.
	ToArchive = "archive"
	// ToGitHub attaches that zip to the project's GitHub release.
	ToGitHub = "github"
)

// Options describes a release of a project.
type Options struct {
	// Project is the mod.
	Project *project.Project
	// To is where the release goes.
	To string
	// Service is the publishing service for ToHyperline.
	Service *publish.Hyperline
	// Version is the release of modlock that a zip carries.
	Version string
	// Dir is the directory ToArchive writes to.
	Dir string
	// Notes says what the release changed.
	Notes string
	// Prerelease publishes for the mod's testers only.
	Prerelease bool
	// AllowFallback publishes a RUNTIME_WASM mod on QuickJS when it could not
	// compile.
	AllowFallback bool
	// Output receives the tools' own output.
	Output io.Writer
}

// Run builds, checks and publishes the project, sending its progress to send.
// It checks the options before it builds.
func Run(ctx context.Context, options Options, send report.Func) (*Outcome, error) {
	// Check the options. Only the service has prereleases.
	if to := options.To; to != ToHyperline && to != ToArchive && to != ToGitHub {
		return nil, errors.Errorf("--to names %q; choose hyperline, archive or github", to)
	}
	if options.Prerelease && options.To != ToHyperline {
		return nil, errors.New("--prerelease publishes to hyperline only")
	}

	// Build and check the mod.
	opened := options.Project
	mod, err := builtMod(ctx, opened, project.Release, options.Output, send)
	if err != nil {
		return nil, err
	}
	if err := checkRuntime(opened.Manifest.GetRuntime(), mod.Manifest.GetRuntime(), options.AllowFallback); err != nil {
		return nil, err
	}
	mod.Notes, mod.Prerelease = options.Notes, options.Prerelease

	// Publish it.
	done := outcome(mod.Manifest)
	switch options.To {
	case ToHyperline:
		done.Release, err = options.Service.Publish(ctx, mod)
	case ToArchive:
		done.Location, err = publish.Archive(ctx, mod, options.Version, options.Dir)
	default:
		done.Location, err = toGitHub(ctx, options, mod)
	}
	if err != nil {
		return nil, err
	}
	send(published(options.To, done))
	return done, nil
}

// Playtest builds the project for QuickJS, which takes a moment, and publishes
// it through linked as the next playtest version. The version goes into the
// built mod only, and the project's mod.json keeps its own.
func Playtest(ctx context.Context, opened *project.Project, linked *publish.Linked, notes string, output io.Writer, send report.Func) (*Outcome, error) {
	// Choose the version, and stamp it into the build.
	versions, err := linked.Versions(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "read the published versions")
	}
	version, err := publish.NextPlaytestVersion(opened.Manifest.GetVersion(), versions)
	if err != nil {
		return nil, err
	}
	opened.Manifest.Version = version

	// Build it. Another build, such as modlock dev's, may have replaced this
	// one with one that has the project's own version.
	mod, err := builtMod(ctx, opened, project.Dev, output, send)
	if err != nil {
		return nil, err
	}
	if mod.Manifest.GetVersion() != version {
		return nil, errors.New("another build replaced this one before it was published; run the command again")
	}

	// Publish it.
	mod.Notes, mod.Prerelease = notes, true
	done := outcome(mod.Manifest)
	if done.Release, err = linked.Publish(ctx, mod); err != nil {
		return nil, err
	}
	send(published(ToHyperline, done))
	return done, nil
}

// builtMod builds opened in mode and returns the checked result.
func builtMod(ctx context.Context, opened *project.Project, mode project.Mode, output io.Writer, send report.Func) (*publish.Mod, error) {
	if err := build.Project(ctx, opened, mode, output, send); err != nil {
		return nil, err
	}
	manifest, err := check.Mod(ctx, os.DirFS(opened.Output()))
	if err != nil {
		return nil, errors.Wrap(err, "check the built mod")
	}
	return &publish.Mod{Dir: opened.Output(), Manifest: manifest}, nil
}

// toGitHub attaches mod's zip to the GitHub release of the mod's version, and
// returns the release's tag.
func toGitHub(ctx context.Context, options Options, mod *publish.Mod) (string, error) {
	// Pack the zip in the temporary directory.
	archive, err := publish.Archive(ctx, mod, options.Version, os.TempDir())
	if err != nil {
		return "", err
	}
	defer os.Remove(archive)

	// Attach it.
	tag := mod.Manifest.GetSlug() + "-v" + mod.Manifest.GetVersion()
	return tag, publish.GitHub(ctx, options.Project.Dir, tag, archive, mod.Notes, options.Output)
}

// checkRuntime refuses a build that runs on another runtime than the mod
// asks for, as a RUNTIME_WASM mod scriptc could not compile does, unless the
// author allows the fallback. The build has already printed why.
func checkRuntime(asked, built wasm.Manifest_Runtime, allowFallback bool) error {
	if asked != wasm.Manifest_RUNTIME_WASM || built == asked || allowFallback {
		return nil
	}
	return errors.New("the mod asks for RUNTIME_WASM, but this build runs on QuickJS, as the warning above says; " +
		"fix what scriptc reports, or publish on QuickJS with --allow-fallback")
}
