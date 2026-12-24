package devtools

import (
	"context"

	"github.com/paralin/modlock/source2/vconsole"
)

// Config supplies what the tools reach outside this package.
type Config struct {
	// Project is the directory of the project the tools use when a call names
	// none. A relative path in any call starts at the working directory.
	Project string
	// Port is the dev server's UDP port when a call names none.
	Port uint
	// Stock reads a file from the installed game for a build, or is nil.
	Stock func(name string) ([]byte, error)
	// Start starts a dev server, which runs until its Stop or the end of ctx.
	Start func(ctx context.Context, start Start) (*Started, error)
	// Starter finds what launches the game's client.
	Starter func() (vconsole.Starter, error)
	// Game finds the installed game's directory of archives, which holds
	// pak01_dir.vpk.
	Game func() (string, error)
	// Render draws a job's pictures into its directory and describes each. It
	// refuses a job of more than most, unless that is zero.
	Render func(ctx context.Context, job Render, most int) ([]Picture, error)
}
