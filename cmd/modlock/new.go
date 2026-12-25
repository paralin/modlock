package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/internal/terminal/prompt"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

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
func newCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:      "new",
		Usage:     "create a mod project in a new directory, asking for its name and language",
		ArgsUsage: "[DIRECTORY]",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "name", Usage: "the mod's display name (default: the directory name in title case)"},
			&cli.StringFlag{Name: "language", Usage: "the source language: typescript, javascript, luau, python or go (default: asks, or typescript without a terminal)"},
		},
		Action: func(c *cli.Context) error {
			if c.NArg() > 1 {
				return errors.New("modlock new takes one directory, such as: modlock new my-mod")
			}
			return cancelled(create(c.Context, out, c.Args().First(), c.String("name"), c.String("language")))
		},
	}
}

// create makes a project at dir, called name, in the language languageFlag
// names, and offers to open it in the person's editor. At a terminal it asks
// for each one that is empty.
func create(ctx context.Context, out *output.Printer, dir, name, languageFlag string) error {
	// Ask a person at a terminal for what the arguments leave out.
	ask := out.Prompt()
	dir, name, err := newTarget(ask, dir, name)
	if err != nil {
		return err
	}
	chosen, err := newLanguage(ask, languageFlag)
	if err != nil {
		return err
	}

	// Fetch this release's library, or the newest one from a
	// development build.
	version := Version
	if version == "dev" {
		version = "latest"
	}
	created, err := project.New(ctx, dir, name, chosen.manifest, version, os.Stderr)
	if err != nil {
		return err
	}
	out.Note("created", created.Manifest.GetSlug(), "in", created.Dir)

	// Offer the Modlock extension to an editor without it.
	chosenEditor := preferredEditor()
	if ask != nil && chosenEditor != nil && os.Getenv("CI") == "" && !chosenEditor.has(project.Extension) {
		if err := offerExtension(ctx, out, ask, *chosenEditor); err != nil {
			return err
		}
	}

	// Open the project in the editor, and give the next steps as
	// separate lines: Windows PowerShell has no && to join them.
	opened, err := openEditor(ask, chosenEditor, created.Dir)
	if err != nil {
		return err
	}
	if !opened && chosen.manifest == wasm.Manifest_LANGUAGE_PYTHON {
		out.Note("open the", dir, "folder itself in your editor, so that it finds the modlock library")
	}
	out.Note("next: cd", dir)
	out.Note("then:", invocation(), "dev")
	return nil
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

// cancelled turns a question the person cancelled into a quiet exit with the
// status of an interrupt, and returns any other error unchanged.
func cancelled(err error) error {
	if errors.Is(err, prompt.ErrCancelled) {
		return cli.Exit("", 130)
	}
	return err
}
