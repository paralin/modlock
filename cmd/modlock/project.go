package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/internal/build"
	"github.com/paralin/modlock/internal/prompt"
	"github.com/paralin/modlock/internal/release"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// maxSessionBytes bounds the sign-in that --session-file reads.
const maxSessionBytes = 64 << 10

// language is one source language modlock new can write a project in.
type language struct {
	// flag is the language's --language value.
	flag string
	// label is the language as a person reads it.
	label string
	// manifest is the language in the mod's manifest.
	manifest wasm.Manifest_Language
}

// languages lists the languages in the order modlock new offers them, with
// the default first.
var languages = []language{
	{flag: "typescript", label: "TypeScript", manifest: wasm.Manifest_LANGUAGE_TYPESCRIPT},
	{flag: "javascript", label: "JavaScript", manifest: wasm.Manifest_LANGUAGE_JAVASCRIPT},
	{flag: "luau", label: "Luau", manifest: wasm.Manifest_LANGUAGE_LUAU},
	{flag: "python", label: "Python", manifest: wasm.Manifest_LANGUAGE_PYTHON},
	{flag: "go", label: "Go", manifest: wasm.Manifest_LANGUAGE_GO},
}

// newCommand creates a mod project. At a terminal it asks for whatever the
// arguments leave out; a script or --json gets no questions.
func newCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:      "new",
		Usage:     "create a mod project in a new directory, asking for its name and language",
		ArgsUsage: "[DIRECTORY]",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "name", Usage: "the mod's display name (default: the directory name in title case)"},
			&cli.StringFlag{Name: "language", Usage: "the source language: typescript, javascript, luau, python or go (default: asks, or typescript without a terminal)"},
		},
		Action: func(c *cli.Context) error {
			// Ask a person at a terminal for what the arguments leave out.
			if c.NArg() > 1 {
				return errors.New("modlock new takes one directory, such as: modlock new my-mod")
			}
			ask := asker(out)
			dir, name, err := newTarget(ask, c.Args().First(), c.String("name"))
			if err != nil {
				return cancelled(err)
			}
			chosen, err := newLanguage(ask, c.String("language"))
			if err != nil {
				return cancelled(err)
			}

			// Fetch this release's library, or the newest one from a
			// development build.
			version := Version
			if version == "dev" {
				version = "latest"
			}
			created, err := project.New(c.Context, dir, name, chosen.manifest, version, os.Stderr)
			if err != nil {
				return err
			}
			out.Print(report.Text("created " + created.Manifest.GetSlug() + " in " + created.Dir))

			// Offer the Modlock extension to an editor without it.
			chosenEditor := preferredEditor()
			if ask != nil && chosenEditor != nil && os.Getenv("CI") == "" && !chosenEditor.has(project.Extension) {
				if err := offerExtension(c.Context, out, ask, *chosenEditor); err != nil {
					return cancelled(err)
				}
			}

			// Open the project in the editor, and give the next steps as
			// separate lines: Windows PowerShell has no && to join them.
			opened, err := openEditor(ask, chosenEditor, created.Dir)
			if err != nil {
				return cancelled(err)
			}
			if !opened && chosen.manifest == wasm.Manifest_LANGUAGE_PYTHON {
				out.Print(report.Text("open the " + dir + " folder itself in your editor, so that it finds the modlock library"))
			}
			out.Print(report.Text("next: cd " + dir))
			out.Print(report.Text("then: " + invocation() + " dev"))
			return nil
		},
	}
}

// invocation returns how the person runs modlock from a terminal: by name
// once it is installed, or through npx when a package runner such as npm
// create started this run from its cache, which is on no PATH.
func invocation() string {
	if _, err := exec.LookPath("modlock"); err == nil || os.Getenv("npm_config_user_agent") == "" {
		return "modlock"
	}
	return "npx @modlock/modlock"
}

// newTarget returns the directory and display name of the project to create
// from the DIRECTORY argument and --name. With no directory it asks for the
// mod's name, which may be a display name such as "Zombie Tag" or a slug
// such as zombie-tag, and creates the project in the directory of its slug.
func newTarget(ask *prompt.Terminal, dir, name string) (string, string, error) {
	// Use the directory the arguments gave.
	if dir != "" {
		return dir, name, nil
	}
	if ask == nil {
		return "", "", errors.New("give the new project's directory, such as: modlock new my-mod")
	}

	// Ask for a name until its directory is free.
	answer, err := ask.Text("Mod name", "My Mod", func(answer string) error {
		slug := project.SlugFor(answer)
		if slug == "" {
			return errors.New("use at least one letter or digit")
		}
		return project.Vacant(slug)
	})
	if err != nil {
		return "", "", err
	}

	// Keep the answer as the display name unless it is already the slug.
	dir = project.SlugFor(answer)
	if name == "" && answer != dir {
		name = answer
	}
	return dir, name, nil
}

// newLanguage returns the language --language selects. With no flag it asks,
// or takes the first language when nobody is there to ask.
func newLanguage(ask *prompt.Terminal, flag string) (language, error) {
	// Take the flag's language.
	flag = strings.ToLower(strings.TrimSpace(flag))
	for _, l := range languages {
		if l.flag == flag {
			return l, nil
		}
	}
	if flag != "" {
		return language{}, errors.Errorf("modlock cannot create %s mods yet; choose typescript, javascript, luau, python or go", flag)
	}
	if ask == nil {
		return languages[0], nil
	}

	// Offer every language, and say which one needs something installed.
	options := make([]prompt.Option, len(languages))
	for i, l := range languages {
		options[i] = prompt.Option{Label: l.label}
		if _, err := exec.LookPath("go"); l.manifest == wasm.Manifest_LANGUAGE_GO && err != nil {
			options[i].Hint = "install Go first, from https://go.dev/dl/"
		}
	}
	selected, err := ask.Select("Language", options, 0)
	if err != nil {
		return language{}, err
	}
	return languages[selected], nil
}

// openEditor offers to open the new project's directory in e, an editor on
// this computer or nil for none, and reports whether it opened. An editor
// that opens the project's own folder finds the project's library and
// settings; one left on the folder above a Python project cannot resolve its
// import of modlock.
func openEditor(ask *prompt.Terminal, e *localEditor, dir string) (bool, error) {
	// Offer it only to a person who has an editor.
	if ask == nil || e == nil {
		return false, nil
	}
	open, err := ask.Confirm("Open "+filepath.Base(dir)+" in "+e.name+"?", true)
	if err != nil || !open {
		return false, err
	}

	// A failure to open leaves the project created, so carry on.
	return exec.Command(e.program, dir).Run() == nil, nil
}

// asker returns the terminal to ask a person questions on, or nil under
// --json or when no person is at a terminal.
func asker(out *printer) *prompt.Terminal {
	if out.json || !terminal(os.Stdin) || !ansi(os.Stderr) {
		return nil
	}
	return prompt.NewTerminal(os.Stdin, os.Stderr, out.errColor)
}

// cancelled turns a question the person cancelled into a quiet exit with the
// status of an interrupt, and returns any other error unchanged.
func cancelled(err error) error {
	if errors.Is(err, prompt.ErrCancelled) {
		return cli.Exit("", 130)
	}
	return err
}

// buildCommand checks and builds a mod project.
func buildCommand(out *printer) *cli.Command {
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
			if err := build.Project(c.Context, opened, buildMode(c), out.stderr, out.Print); err != nil {
				return err
			}

			// Name the result.
			out.Print(report.Text("built " + opened.Output()))
			return nil
		},
	}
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

// publishCommand builds, checks and publishes a mod.
func publishCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:      "publish",
		Usage:     "build and check the mod, then publish it",
		ArgsUsage: "[DIRECTORY]",
		Description: "hyperline uploads the mod to hyperline.gg, signing in through the browser the first time.\n" +
			"archive writes a zip players unpack and run with Play.cmd.\n" +
			"github attaches that zip to the project's GitHub release for the mod's version.",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "to", Value: "hyperline", Usage: "where to publish: hyperline, archive or github"},
			&cli.StringFlag{Name: "origin", Value: publish.DefaultOrigin, Usage: "the Hyperline service to publish to"},
			&cli.StringFlag{Name: "session-file", Usage: "publish to hyperline with the sign-in in `FILE`, or on standard input for -, and never open a browser"},
			&cli.StringFlag{Name: "out", Value: ".", Usage: "the directory archive writes the zip to"},
			&cli.StringFlag{Name: "notes", Usage: "what the release changed, for hyperline and github"},
			&cli.BoolFlag{Name: "prerelease", Usage: "publish to hyperline for the mod's testers only, in its Prerelease games, and leave its games on their release"},
			&cli.BoolFlag{Name: "playtest", Usage: "build quickly and publish through the mod's link as the next playtest version, leaving mod.json as it is"},
			&cli.BoolFlag{Name: "allow-fallback", Usage: "publish a mod that asks for RUNTIME_WASM on QuickJS when scriptc cannot compile it"},
		},
		Action: func(c *cli.Context) error {
			// Read a given sign-in first, so a bad one fails before the build.
			if c.Bool("playtest") && c.String("session-file") != "" {
				return errors.New("--playtest publishes with the mod's link; leave out --session-file")
			}
			session, err := givenSession(c.String("session-file"), os.Stdin)
			if err != nil {
				return err
			}

			// Open the project. A playtest has its own quick build.
			opened, err := openProject(c)
			if err != nil {
				return err
			}
			if c.Bool("playtest") {
				if c.String("to") != release.ToHyperline {
					return errors.New("--playtest publishes to hyperline only")
				}
				return publishPlaytest(c, out, opened)
			}

			// Build and publish it.
			service, err := hyperlineService(c.String("origin"))
			if err != nil {
				return err
			}
			service.Session = session
			options := release.Options{
				Project:       opened,
				To:            c.String("to"),
				Service:       service,
				Version:       Version,
				Dir:           c.String("out"),
				Notes:         c.String("notes"),
				Prerelease:    c.Bool("prerelease"),
				AllowFallback: c.Bool("allow-fallback"),
				Output:        out.stderr,
			}
			done, err := release.Run(c.Context, options, out.Print)
			if err != nil {
				return err
			}

			// Say where it is.
			switch options.To {
			case release.ToArchive:
				out.Print(report.Text("wrote " + done.Location))
				return nil
			case release.ToGitHub:
				out.Print(report.Text("published " + done.Name + " to the GitHub release " + done.Location))
				return nil
			default:
				return describeRelease(out, service.Origin, done, options.Prerelease)
			}
		},
	}
}

// publishPlaytest publishes opened through the mod's link as the next playtest
// version.
func publishPlaytest(c *cli.Context, out *printer, opened *project.Project) error {
	// Publish it through the link.
	_, link, err := chooseLink(opened.Manifest.GetSlug())
	if err != nil {
		return err
	}
	done, err := release.Playtest(c.Context, opened, &publish.Linked{Link: link}, c.String("notes"), out.stderr, out.Print)
	if err != nil {
		return err
	}

	// Report the review.
	if done.Release.GetReviewState() == publish.ReviewState_REVIEW_STATE_REJECTED {
		return errors.Errorf("%s was rejected: %s", done.Name, done.Release.GetReviewNote())
	}
	out.Print(report.Text("published " + done.Name + " for playtests; an open playtest loads it in place"))
	return nil
}

// describeRelease reports where done is on the service at origin, what the
// service found worth fixing, and its review. A release that did not come out
// as asked is an error.
func describeRelease(out *printer, origin string, done *release.Outcome, prerelease bool) error {
	// Name the mod's page, which every release has, even one without a game to
	// play.
	name, recorded := done.Name, done.Release
	out.Print(report.Text("uploaded " + name + "; open it at " + strings.TrimSuffix(origin, "/") + "/creators/mods/" + done.Slug))
	for _, warning := range recorded.GetWarnings() {
		out.Print(report.Text("warning: " + warning))
	}

	// Report the review.
	if prerelease && !recorded.GetPrerelease() {
		return errors.Errorf("%s was published as a release, because %s does not know prereleases yet; "+
			"choose an earlier release current or withdraw it on hyperline.gg", name, origin)
	}
	said := "published " + name + "; it appears once a reviewer approves it"
	switch state := recorded.GetReviewState(); {
	case state == publish.ReviewState_REVIEW_STATE_REJECTED:
		return errors.Errorf("%s was rejected: %s", name, recorded.GetReviewNote())
	case state != publish.ReviewState_REVIEW_STATE_APPROVED && state != publish.ReviewState_REVIEW_STATE_APPROVED_FOR_SERVERS:
	case prerelease:
		said = "published " + name + " as the prerelease; the mod's testers play it in its Prerelease games, and choosing it current makes it the release"
	case state == publish.ReviewState_REVIEW_STATE_APPROVED:
		said = "published " + name + "; players can install it now"
	default:
		said = "published " + name + "; it plays on hyperline.gg's game servers now, and on players' PCs once a reviewer approves it"
	}
	out.Print(report.Text(said))
	return nil
}

// givenSession reads the sign-in that --session-file names, from input for -,
// or returns nil when it names none.
func givenSession(name string, input io.Reader) (*publish.Session, error) {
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
	session := &publish.Session{}
	if session.UnmarshalJSON(data) != nil || session.GetToken() == "" {
		return nil, errors.New("--session-file holds no sign-in")
	}
	return session, nil
}
