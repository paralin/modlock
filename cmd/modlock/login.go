package main

import (
	"os"

	"github.com/aperturerobotics/cli"
	modpublish "github.com/paralin/modlock/publish"
)

// loginCommand signs modlock in to Hyperline, so host, join and publish route
// through the site.
func loginCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:  "login",
		Usage: "sign in to hyperline.gg through the browser, so host, join and publish go through the site",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "origin", Value: modpublish.DefaultOrigin, Usage: "the Hyperline service to sign in to"},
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
			out.note("signed in as", session.GetName())
			return nil
		},
	}
}

// logoutCommand removes the saved Hyperline sign-in.
func logoutCommand(out *printer) *cli.Command {
	return &cli.Command{
		Name:  "logout",
		Usage: "remove the saved hyperline.gg sign-in; host and join need a sign-in again",
		Action: func(c *cli.Context) error {
			// Remove the session.
			service, err := hyperlineService(modpublish.DefaultOrigin)
			if err != nil {
				return err
			}
			if err := service.SignOut(); err != nil {
				return err
			}

			// The daemon's peer watches the saved sign-in.
			out.note("signed out")
			return nil
		},
	}
}

// hyperlineService returns the Hyperline service at origin with the saved
// sign-in, printing the sign-in's own prompts.
func hyperlineService(origin string) (*modpublish.Hyperline, error) {
	sessionFile, err := hyperlineSessionFile()
	if err != nil {
		return nil, err
	}
	return &modpublish.Hyperline{Origin: origin, SessionFile: sessionFile, Output: os.Stderr}, nil
}
