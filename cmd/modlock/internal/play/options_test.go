package play

import (
	"slices"
	"testing"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/server"
)

// TestVConsoleIsOptIn leaves the game's console closed for dev and play unless
// --vconsole asks for it, and refuses options that contradict it.
func TestVConsoleIsOptIn(t *testing.T) {
	// run reads arguments as a command does.
	run := func(command *cli.Command, args ...string) (open bool, err error) {
		app := &cli.App{Name: "modlock", Commands: []*cli.Command{{
			Name:  command.Name,
			Flags: command.Flags,
			Action: func(c *cli.Context) error {
				options, err := server.ReadOptions(c)
				open = options.VConsole
				return err
			},
		}}}
		err = app.RunContext(t.Context(), append([]string{"modlock", command.Name}, args...))
		return open, err
	}
	for _, command := range []*cli.Command{DevCommand(&output.Printer{}, nil), Command(&output.Printer{}, nil)} {
		if open, err := run(command); open || err != nil {
			t.Errorf("%s: open %v, %v", command.Name, open, err)
		}
		if open, err := run(command, "--vconsole", "--vconsole-port", "29123"); !open || err != nil {
			t.Errorf("%s --vconsole: open %v, %v", command.Name, open, err)
		}
		for _, refused := range [][]string{
			{"--vconsole-port", "29123"},
			{"--vconsole", "--no-game"},
			{"--vconsole", "--vconsole-port", "70000"},
		} {
			if _, err := run(command, slices.Clone(refused)...); err == nil {
				t.Errorf("%s took %q", command.Name, refused)
			}
		}
	}
}
