package main

import (
	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/loopback"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/render"
	"github.com/paralin/modlock/internal/studio"
)

// studioCommand serves Modlock Studio on a loopback port until interrupted.
func studioCommand(out *output.Printer) *cli.Command {
	return &cli.Command{
		Name:  "studio",
		Usage: "open Modlock Studio in a browser to browse the game's assets",
		Description: "Modlock Studio reads the game's models, materials, textures and sounds from your own\n" +
			"Deadlock install, found through Steam or DEADLOCK_DIR, and previews them in the page.",
		Flags: []cli.Flag{
			&cli.IntFlag{Name: "port", Value: 7777, Usage: "the loopback `PORT` to serve on, or a free one when taken"},
		},
		Subcommands: []*cli.Command{render.Command(out)},
		Action: func(c *cli.Context) error {
			out.Header("studio", "")

			// Open the game's archive; without it the page still serves and
			// says why.
			page, assets, err := render.Open(c.Context, out)
			if err != nil {
				return err
			}

			// Serve the page until interrupted.
			listener, err := loopback.Listen(c.Int("port"))
			if err != nil {
				return err
			}
			out.Field("studio", "http://"+listener.Addr().String()+"/")
			return loopback.Serve(c.Context, listener, studio.Handler(page, assets, nil))
		},
	}
}
