// Package account signs this PC in to Hyperline.
package account

import (
	"os"
	"path/filepath"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	modpublish "github.com/paralin/modlock/publish"
	"github.com/pkg/errors"
)

// LoginCommand signs modlock in to Hyperline, so host, join and publish route
// through the site.
func LoginCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:  "login",
		Usage: "sign in to hyperline.gg through the browser, so you can host, join and publish",
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "origin", Value: modpublish.DefaultOrigin, Usage: "the Hyperline service to sign in to"},
		},
		Action: func(c *cli.Context) error {
			// Sign in and save the session.
			service, err := Service(c.String("origin"))
			if err != nil {
				return err
			}
			session, err := service.SignIn(c.Context)
			if err != nil {
				return err
			}

			// The daemon's peer watches the saved sign-in.
			out.Note("signed in as", session.GetName())
			return nil
		},
	}
}

// LogoutCommand removes the saved Hyperline sign-in.
func LogoutCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:  "logout",
		Usage: "remove the saved hyperline.gg sign-in; sign in again before you host or join",
		Action: func(c *cli.Context) error {
			// Remove the session.
			service, err := Service(modpublish.DefaultOrigin)
			if err != nil {
				return err
			}
			if err := service.SignOut(); err != nil {
				return err
			}

			// The daemon's peer watches the saved sign-in.
			out.Note("signed out")
			return nil
		},
	}
}

// Service returns the Hyperline service at origin with the saved
// sign-in, printing the sign-in's own prompts.
func Service(origin string) (*modpublish.Hyperline, error) {
	sessionFile, err := SessionFile()
	if err != nil {
		return nil, err
	}
	return &modpublish.Hyperline{Origin: origin, SessionFile: sessionFile, Output: os.Stderr}, nil
}

// SessionFile is where modlock saves the creator's Hyperline sign-in.
func SessionFile() (string, error) {
	config, err := os.UserConfigDir()
	if err != nil {
		return "", errors.Wrap(err, "find the configuration directory")
	}
	return filepath.Join(config, "modlock", "hyperline-session.json"), nil
}
