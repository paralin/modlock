// Package published holds the commands about mods on a publishing service:
// publishing one, and reading and answering what happens in its games.
package published

import (
	"io"
	"os"
	"slices"
	"strings"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/cmd/modlock/internal/account"
	"github.com/paralin/modlock/cmd/modlock/internal/build"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/project"
	modpublish "github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// maxSessionBytes bounds the sign-in that --session-file reads.
const maxSessionBytes = 64 << 10

// PublishCommand builds, checks and publishes a mod.
func PublishCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:      "publish",
		Usage:     "build and check the mod, then publish it",
		ArgsUsage: "[DIRECTORY]",
		Description: "hyperline uploads the mod to hyperline.gg, signing in through the browser the first time.\n" +
			"archive writes a zip players unpack and run with Play.cmd.\n" +
			"github attaches that zip to the project's GitHub release for the mod's version.",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "to", Value: "hyperline", Usage: "where to publish: hyperline, archive or github"},
			&cli.StringFlag{Name: "origin", Value: modpublish.DefaultOrigin, Usage: "the Hyperline service to publish to"},
			&cli.StringFlag{Name: "session-file", Usage: "publish to hyperline with the sign-in in `FILE`, or on standard input for -, and never open a browser"},
			&cli.StringFlag{Name: "out", Value: ".", Usage: "the directory archive writes the zip to"},
			&cli.StringFlag{Name: "notes", Usage: "what the release changed, for hyperline and github"},
			&cli.BoolFlag{Name: "prerelease", Usage: "publish to hyperline for the mod's testers only, in its Prerelease games, and leave its games on their release"},
			&cli.BoolFlag{Name: "playtest", Usage: "build quickly and publish through the mod's link as the next playtest version, leaving mod.json as it is"},
			&cli.BoolFlag{Name: "allow-fallback", Usage: "publish a mod that asks for RUNTIME_WASM on QuickJS when WebAssembly compilation fails"},
		},
		Action: func(c *cli.Context) error { return publishMod(c, out) },
	}
}

// publishMod builds and checks the project the command names, and publishes it
// to the place --to names.
func publishMod(c *cli.Context, out *output.Printer) error {
	// Read a given sign-in first, so a bad one fails before the build.
	if c.Bool("playtest") && c.String("session-file") != "" {
		return errors.New("--playtest publishes with the mod's link; leave out --session-file")
	}
	session, err := givenSession(c.String("session-file"), os.Stdin)
	if err != nil {
		return err
	}

	// Open the project. A playtest has its own quick build.
	opened, err := build.Open(c)
	if err != nil {
		return err
	}
	if c.Bool("playtest") {
		if c.String("to") != "hyperline" {
			return errors.New("--playtest publishes to hyperline only")
		}
		return publishPlaytest(c, out, opened)
	}

	// Build and check the mod.
	if err := build.Project(c.Context, out, opened, project.Release); err != nil {
		return err
	}
	manifest, err := check.Mod(c.Context, os.DirFS(opened.Output()))
	if err != nil {
		return errors.Wrap(err, "check the built mod")
	}
	if err := checkRuntime(opened.Manifest.GetRuntime(), manifest.GetRuntime(), c.Bool("allow-fallback")); err != nil {
		return err
	}
	mod := &modpublish.Mod{Dir: opened.Output(), Manifest: manifest, Notes: c.String("notes"), Prerelease: c.Bool("prerelease")}

	// Publish to the chosen place. Only Hyperline has prereleases.
	if mod.Prerelease && c.String("to") != "hyperline" {
		return errors.New("--prerelease publishes to hyperline only")
	}
	switch to := c.String("to"); to {
	case "hyperline":
		return publishHyperline(c, out, mod, modName(manifest), session)
	case "archive":
		return publishArchive(c, out, mod)
	case "github":
		return publishGitHub(c, out, mod, opened.Dir)
	default:
		return errors.Errorf("--to names %q; choose hyperline, archive or github", to)
	}
}

// modName names a mod's version to a person, such as "zombie-tag 1.0.0".
func modName(manifest *wasm.Manifest) string {
	return manifest.GetSlug() + " " + manifest.GetVersion()
}

// publishArchive writes mod as a zip into the --out directory.
func publishArchive(c *cli.Context, out *output.Printer, mod *modpublish.Mod) error {
	// Write the zip.
	archive, err := modpublish.Archive(c.Context, mod, out.Version, c.String("out"))
	if err != nil {
		return err
	}

	// Say where it is.
	out.Published("archive", nil, archive)
	out.Note("wrote", archive)
	return nil
}

// publishGitHub attaches mod's zip to the GitHub release for its version, in
// the repository of the project at dir.
func publishGitHub(c *cli.Context, out *output.Printer, mod *modpublish.Mod, dir string) error {
	// Write the zip where it can be removed.
	archive, err := modpublish.Archive(c.Context, mod, out.Version, os.TempDir())
	if err != nil {
		return err
	}
	defer os.Remove(archive)

	// Attach it to the release.
	tag := mod.Manifest.GetSlug() + "-v" + mod.Manifest.GetVersion()
	if err := modpublish.GitHub(c.Context, dir, tag, archive, mod.Notes, os.Stderr); err != nil {
		return err
	}
	out.Published("github", nil, tag)
	out.Note("published", modName(mod.Manifest), "to the GitHub release", tag)
	return nil
}

// givenSession reads the sign-in that --session-file names, from input for -,
// or returns nil when it names none.
func givenSession(name string, input io.Reader) (*modpublish.Session, error) {
	// Take the file, or standard input.
	switch name {
	case "":
		return nil, nil
	case "-":
	default:
		file, err := os.Open(name)
		if err != nil {
			return nil, errors.Wrap(err, "read the sign-in")
		}
		defer file.Close()
		input = file
	}

	// Decode it. The error leaves out the content, which holds a credential.
	data, err := io.ReadAll(io.LimitReader(input, maxSessionBytes))
	if err != nil {
		return nil, errors.Wrap(err, "read the sign-in")
	}
	session := &modpublish.Session{}
	if session.UnmarshalJSON(data) != nil || session.GetToken() == "" {
		return nil, errors.New("--session-file holds no sign-in")
	}
	return session, nil
}

// publishHyperline uploads mod to Hyperline with session, or with the saved
// sign-in when it is nil, and reports its review.
func publishHyperline(c *cli.Context, out *output.Printer, mod *modpublish.Mod, name string, session *modpublish.Session) error {
	// Upload it.
	service, err := account.Service(c.String("origin"))
	if err != nil {
		return err
	}
	service.Session = session
	release, err := service.Publish(c.Context, mod)
	if err != nil {
		return err
	}

	// Name the mod's page, which every release has, even one without a game to
	// play.
	out.Published("hyperline", release, "")
	out.Note("uploaded " + name + "; open it at " + strings.TrimSuffix(service.Origin, "/") + "/creators/mods/" + mod.Manifest.GetSlug())

	// Print what the service found worth fixing.
	for _, warning := range release.GetWarnings() {
		out.Note("warning: " + warning)
	}

	// Report the review.
	if mod.Prerelease && !release.GetPrerelease() {
		return errors.Errorf("%s was published as a release, because %s does not know prereleases yet; "+
			"choose an earlier release current or withdraw it on hyperline.gg", name, c.String("origin"))
	}
	approved := []modpublish.ReviewState{
		modpublish.ReviewState_REVIEW_STATE_APPROVED,
		modpublish.ReviewState_REVIEW_STATE_APPROVED_FOR_SERVERS,
	}
	if mod.Prerelease && slices.Contains(approved, release.GetReviewState()) {
		out.Note("published " + name + " as the prerelease; the mod's testers play it in its Prerelease games, and choosing it current makes it the release")
		return nil
	}
	switch release.GetReviewState() {
	case modpublish.ReviewState_REVIEW_STATE_APPROVED:
		out.Note("published " + name + "; players can install it now")
	case modpublish.ReviewState_REVIEW_STATE_APPROVED_FOR_SERVERS:
		out.Note("published " + name + "; it plays on hyperline.gg's game servers now, and on players' PCs once a reviewer approves it")
	case modpublish.ReviewState_REVIEW_STATE_REJECTED:
		return errors.Errorf("%s was rejected: %s", name, release.GetReviewNote())
	default:
		out.Note("published " + name + "; it appears once a reviewer approves it")
	}
	return nil
}

// publishPlaytest builds the project for QuickJS, which takes a moment, and
// publishes it through the mod's link as the next playtest version. The
// version goes into the built mod only, and the project's mod.json keeps its
// own.
func publishPlaytest(c *cli.Context, out *output.Printer, opened *project.Project) error {
	// Find the link to this mod.
	_, link, err := chooseLink(opened.Manifest.GetSlug())
	if err != nil {
		return err
	}
	linked := &modpublish.Linked{Link: link}

	// Choose the version, and stamp it into the build.
	versions, err := linked.Versions(c.Context)
	if err != nil {
		return errors.Wrap(err, "read the published versions")
	}
	version, err := modpublish.NextPlaytestVersion(opened.Manifest.GetVersion(), versions)
	if err != nil {
		return err
	}
	opened.Manifest.Version = version
	if err := build.Project(c.Context, out, opened, project.Dev); err != nil {
		return err
	}

	// Check the built mod. Another build, such as modlock dev's, may have
	// replaced it with one that has the project's own version.
	manifest, err := check.Mod(c.Context, os.DirFS(opened.Output()))
	if err != nil {
		return errors.Wrap(err, "check the built mod")
	}
	if manifest.GetVersion() != version {
		return errors.New("another build replaced this one before it was published; run the command again")
	}

	// Publish it.
	mod := &modpublish.Mod{Dir: opened.Output(), Manifest: manifest, Notes: c.String("notes"), Prerelease: true}
	release, err := linked.Publish(c.Context, mod)
	if err != nil {
		return err
	}
	out.Published("hyperline", release, "")
	name := modName(manifest)
	if release.GetReviewState() == modpublish.ReviewState_REVIEW_STATE_REJECTED {
		return errors.Errorf("%s was rejected: %s", name, release.GetReviewNote())
	}
	out.Note("published " + name + " for playtests; an open playtest loads it in place")
	return nil
}

// checkRuntime refuses a build that runs on another runtime than the mod
// asks for, as a RUNTIME_WASM mod BloodJS AOT could not compile does, unless
// the author allows the fallback. The build has already printed why.
func checkRuntime(asked, built wasm.Manifest_Runtime, allowFallback bool) error {
	if asked != wasm.Manifest_RUNTIME_WASM || built == asked || allowFallback {
		return nil
	}
	return errors.New("the mod asks for RUNTIME_WASM, but this build runs on QuickJS, as the warning above says; " +
		"fix what the compiler reports, or publish on QuickJS with --allow-fallback")
}
