package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/aperturerobotics/cli"
	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/publish"
	"github.com/pkg/errors"
)

// loginCommand signs modlock in to Hyperline, so host, join and publish route
// through the site.
func loginCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:  "login",
		Usage: "sign in to hyperline.gg through the browser, so you can host, join and publish",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "origin", Value: publish.DefaultOrigin, Usage: "the Hyperline service to sign in to"},
		},
		Action: func(c *cli.Context) error {
			// Sign in and save the session.
			service, err := hyperlineService(c.String("origin"))
			if err != nil {
				return err
			}
			session, err := service.SignIn(c.Context)
			if err != nil {
				return err
			}

			// The daemon's peer watches the saved sign-in.
			out.Print(report.Text("signed in as " + session.GetName()))
			return nil
		},
	}
}

// logoutCommand removes the saved Hyperline sign-in.
func logoutCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:  "logout",
		Usage: "remove the saved hyperline.gg sign-in; sign in again before you host or join",
		Action: func(c *cli.Context) error {
			// Remove the session.
			service, err := hyperlineService(publish.DefaultOrigin)
			if err != nil {
				return err
			}
			if err := service.SignOut(); err != nil {
				return err
			}

			// The daemon's peer watches the saved sign-in.
			out.Print(report.Text("signed out"))
			return nil
		},
	}
}

// hyperlineService returns the Hyperline service at origin with the saved
// sign-in, printing the sign-in's own prompts.
func hyperlineService(origin string) (*publish.Hyperline, error) {
	sessionFile, err := hyperlineSessionFile()
	if err != nil {
		return nil, err
	}
	return &publish.Hyperline{Origin: origin, SessionFile: sessionFile, Output: os.Stderr}, nil
}

// hyperlineSessionFile is where modlock saves the creator's Hyperline sign-in.
func hyperlineSessionFile() (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", errors.Wrap(err, "find the configuration directory")
	}
	return filepath.Join(config, "modlock", "hyperline-session.json"), nil
}

// modFlag chooses one of several linked mods.
var modFlag = &cli.StringFlag{Name: "mod", Usage: "the linked mod's slug; defaults to the mod.json here, or the only linked mod"}

// linkCommand trades a code for a playtest link to one mod.
func linkCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:      "link",
		Usage:     "link this PC to one mod's playtests, with a code from the mod's page",
		ArgsUsage: "CODE",
		Description: "A link opens one mod's playtests without your sign-in. With it, watch prints what\n" +
			"happens in them, say answers in the lobby, problem shows a failure in full and\n" +
			"publish --playtest sends a new version. A new link to a mod replaces the last one.",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "origin", Value: publish.DefaultOrigin, Usage: "the Hyperline service that made the code"},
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
			out.Print(report.Event(&modcli.Event{Body: &modcli.Event_Linked{Linked: &modcli.Linked{
				Slug: link.GetSlug(), ModName: link.GetModName(), Repository: link.GetRepository(),
			}}}))
			return nil
		},
	}
}

// watchCommand waits for events from a linked mod's playtests.
func watchCommand(out *printer) *cli.Command {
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
			watch := publish.NewPlaytestWatch(links, link, out.playtest, func(lost error) {
				fmt.Fprintf(out.stderr, "%v; connecting again\n", lost)
			})
			if c.Bool("again") {
				found, err := watch.Again()
				if err == nil && !found {
					out.Print(report.Text("no saved events to print again"))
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
func sayCommand(out *printer) *cli.Command {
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
			if err := (&publish.Linked{Link: link}).Say(c.Context, c.String("lobby"), text); err != nil {
				return err
			}
			out.Print(report.Text("said it in the lobby"))
			return nil
		},
	}
}

// problemCommand prints one problem in full.
func problemCommand(out *printer) *cli.Command {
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
			problem, err := (&publish.Linked{Link: link}).Problem(c.Context, c.Args().First())
			if err != nil {
				return err
			}

			return out.document(problem, func(w io.Writer) { printProblem(w, problem) })
		},
	}
}

// playtestLinks returns the saved links, which stay apart from the saved
// sign-in beside them.
func playtestLinks() (*publish.Links, error) {
	sessionFile, err := hyperlineSessionFile()
	if err != nil {
		return nil, err
	}
	return &publish.Links{Dir: filepath.Join(filepath.Dir(sessionFile), "hyperline-links")}, nil
}

// chooseLink returns the link to the mod slug. When slug is empty it takes the
// mod whose mod.json is here, or else the only linked mod.
func chooseLink(slug string) (*publish.Links, *publish.Link, error) {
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
