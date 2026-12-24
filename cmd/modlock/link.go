package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/cmd/modlock/internal/account"
	"github.com/paralin/modlock/cmd/modlock/internal/build"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/project"
	modpublish "github.com/paralin/modlock/publish"
	"github.com/pkg/errors"
)

// modFlag chooses one of several linked mods.
var modFlag = &cli.StringFlag{Name: "mod", Usage: "the linked mod's slug; defaults to the mod.json here, or the only linked mod"}

// linkCommand trades a code for a playtest link to one mod.
func linkCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:      "link",
		Usage:     "link this PC to one mod's playtests, with a code from the mod's page",
		ArgsUsage: "CODE",
		Description: "A link opens one mod's playtests without your sign-in. With it, watch prints what\n" +
			"happens in them, say answers in the lobby, problem shows a failure in full and\n" +
			"publish --playtest sends a new version. A new link to a mod replaces the last one.",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "origin", Value: modpublish.DefaultOrigin, Usage: "the Hyperline service that made the code"},
		},
		Action: func(c *cli.Context) error {
			// Trade the code for a saved link.
			if c.NArg() != 1 {
				return errors.New("pass the code from the mod's page, as in modlock link CODE")
			}
			links, err := playtestLinks()
			if err != nil {
				return err
			}
			link, err := links.Redeem(c.Context, c.String("origin"), c.Args().First())
			if err != nil {
				return err
			}

			// Name the mod and where its source is.
			out.Linked(link)
			return nil
		},
	}
}

// watchCommand waits for events from a linked mod's playtests.
func watchCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:  "watch",
		Usage: "wait for the linked mod's next playtest events, print them and exit",
		Description: "The events are chat lines, players joining and leaving, lobbies, versions that\n" +
			"loaded or failed, and problems. Each run starts by marking the events the last run\n" +
			"printed as handled, then waits for the next ones. A run that stops before it has\n" +
			"printed everything leaves its events for the next run to print again. If you lost\n" +
			"the events a run printed, use --again before the next run marks them as handled.",
		Flags: []cli.Flag{
			modFlag,
			&cli.BoolFlag{Name: "follow", Usage: "keep printing events until interrupted"},
			&cli.BoolFlag{Name: "again", Usage: "print the last events again and exit, without marking them as handled"},
		},
		Action: func(c *cli.Context) error {
			// Find the link.
			if c.Bool("again") && c.Bool("follow") {
				return errors.New("choose --again or --follow")
			}
			links, link, err := chooseLink(c.String("mod"))
			if err != nil {
				return err
			}

			// Print the last batch again, if one is still saved.
			watch := modpublish.NewPlaytestWatch(links, link, out.Playtest, func(lost error) {
				fmt.Fprintf(os.Stderr, "%v; connecting again\n", lost)
			})
			if c.Bool("again") {
				found, err := watch.Again()
				if err == nil && !found {
					out.Note("no saved events to print again")
				}
				return err
			}

			// Wait for events, and stop quietly when interrupted.
			err = watch.Run(c.Context, c.Bool("follow"))
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		},
	}
}

// sayCommand posts the mod's line to a lobby.
func sayCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:      "say",
		Usage:     "post a line from the linked mod in its playtest's lobby chat",
		ArgsUsage: "TEXT",
		Flags: []cli.Flag{
			modFlag,
			&cli.StringFlag{Name: "lobby", Usage: "the lobby's id; needed when several playtests are open"},
		},
		Action: func(c *cli.Context) error {
			// Join the words, so a line needs no quotes.
			text := strings.TrimSpace(strings.Join(c.Args().Slice(), " "))
			if text == "" {
				return errors.New("pass the text to say")
			}
			_, link, err := chooseLink(c.String("mod"))
			if err != nil {
				return err
			}

			// Post the line.
			if err := (&modpublish.Linked{Link: link}).Say(c.Context, c.String("lobby"), text); err != nil {
				return err
			}
			out.Note("said it in the lobby")
			return nil
		},
	}
}

// problemCommand prints one problem in full.
func problemCommand() *cli.Command {
	return &cli.Command{
		Name:      "problem",
		Usage:     "show one of the linked mod's problems in full: its error, stacks and log lines",
		ArgsUsage: "ID",
		Flags:     []cli.Flag{modFlag},
		Action: func(c *cli.Context) error {
			// Fetch the problem.
			if c.NArg() != 1 {
				return errors.New("pass the problem's id, which modlock watch and modlock problems print")
			}
			_, link, err := chooseLink(c.String("mod"))
			if err != nil {
				return err
			}
			problem, err := (&modpublish.Linked{Link: link}).Problem(c.Context, c.Args().First())
			if err != nil {
				return err
			}

			// Print it as problems does.
			if c.Bool("json") {
				return writeJSON(os.Stdout, problem)
			}
			printProblem(os.Stdout, problem)
			return nil
		},
	}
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
	name := manifest.GetSlug() + " " + version
	if release.GetReviewState() == modpublish.ReviewState_REVIEW_STATE_REJECTED {
		return errors.Errorf("%s was rejected: %s", name, release.GetReviewNote())
	}
	out.Note("published " + name + " for playtests; an open playtest loads it in place")
	return nil
}

// playtestLinks returns the saved links, which stay apart from the saved
// sign-in beside them.
func playtestLinks() (*modpublish.Links, error) {
	sessionFile, err := account.SessionFile()
	if err != nil {
		return nil, err
	}
	return &modpublish.Links{Dir: filepath.Join(filepath.Dir(sessionFile), "hyperline-links")}, nil
}

// chooseLink returns the link to the mod slug. When slug is empty it takes the
// mod whose mod.json is here, or else the only linked mod.
func chooseLink(slug string) (*modpublish.Links, *modpublish.Link, error) {
	// Name the mod.
	links, err := playtestLinks()
	if err != nil {
		return nil, nil, err
	}
	if manifest, err := project.ReadManifest("."); slug == "" && err == nil {
		slug = manifest.GetSlug()
	}
	if slug == "" {
		slugs, err := links.Slugs()
		if err != nil {
			return nil, nil, err
		}
		switch len(slugs) {
		case 0:
			return nil, nil, errors.New("no mod is linked; run modlock link CODE with a code from the mod's page")
		case 1:
			slug = slugs[0]
		default:
			return nil, nil, errors.New("several mods are linked; choose one with --mod: " + strings.Join(slugs, ", "))
		}
	}

	// Open its link.
	link, err := links.Open(slug)
	if err != nil {
		return nil, nil, err
	}
	if link == nil {
		return nil, nil, errors.Errorf("%s is not linked; run modlock link CODE with a code from the mod's page", slug)
	}
	return links, link, nil
}
