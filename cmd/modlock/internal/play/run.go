package play

import (
	"bufio"
	"cmp"
	"context"
	"os"
	"strings"

	"github.com/aperturerobotics/cli"
	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/server"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/pkg/errors"
)

// consoleService is the mod-hosted service whose "run" method evaluates a
// console snippet and returns its formatted output.
const consoleService = "console"

// company is who plays in a session: the player on this PC, whose controllers
// it reads, or with --host or --lobby their friends too. A hosted session's
// daemon feeds this PC's player itself, so one of the two is nil.
type company struct {
	// guests keeps every player's interface for the guests.
	guests *hostFeed
	// alone reads the controllers of the only player.
	alone *localControllers
}

// gather returns the company of the session a command's flags describe. Call it
// before the session's first event, since both follow the players from there.
func gather(c *cli.Context, out *output.Printer) *company {
	if !c.Bool("host") && !c.Bool("lobby") {
		return &company{alone: followControllers(c.Context, out)}
	}
	guests := newHostFeed()
	out.Tap(guests.observe)
	return &company{guests: guests}
}

// run runs the session of a started server with the mods built at mods, and
// its company, until the server ends, or ends it on Ctrl-C. Each line of
// standard input that starts with > runs in the mod that started last, as a
// line at its language's console. Every other line is the player's command.
// With --json each line is a cli.Input, and the session also ends when standard
// input closes, because a program cannot send Ctrl-C to a Windows process.
func run(c *cli.Context, out *output.Printer, running server.Server, players *company, mods []string) error {
	// Let the players in.
	switch game := running.Host(); {
	case players.guests != nil:
		go host(c, out, game, players.guests, mods)
	case game != nil:
		go players.alone.feed(c.Context, game)
	}

	// Read the lines, and stop on closed input for a program.
	ctx, cancel := context.WithCancel(c.Context)
	defer cancel()
	go func() {
		lines := bufio.NewScanner(os.Stdin)
		for lines.Scan() {
			input(ctx, out, running, lines.Text())
		}
		if out.JSON {
			cancel()
		}
	}()

	// Stop the server on every return, and wait for it. A stop the user asked
	// for is not an error.
	defer running.Stop()
	stop := context.AfterFunc(ctx, running.Stop)
	defer stop()
	err := running.Wait()
	if ctx.Err() != nil {
		return nil
	}
	return errors.Wrap(err, "the server stopped")
}

// input takes one line of standard input: a console line for a mod, or the
// player's input. A person types the line; a program sends a cli.Input as
// JSON.
func input(ctx context.Context, out *output.Printer, running server.Server, line string) {
	// Read a program's input; a person's line is a console line or a command.
	in := &modcli.Input{Body: &modcli.Input_Command{Command: line}}
	if code, console := strings.CutPrefix(strings.TrimSpace(line), ">"); console {
		in = &modcli.Input{Body: &modcli.Input_Console{Console: &modcli.ConsoleLine{Code: code}}}
	}
	if out.JSON {
		in = &modcli.Input{}
		if err := in.UnmarshalJSON([]byte(line)); err != nil {
			out.Note("the input is not a cli.Input:", err)
			return
		}
	}

	// Give the player's input to the mods.
	console := in.GetConsole()
	if console == nil {
		if note := running.Input(ctx, in); note != "" {
			out.Note(note)
		}
		return
	}

	// Run a console line in its mod, or in the one that started last.
	call := &control.ModCall{
		Mod:     cmp.Or(console.GetMod(), out.Started()),
		Service: consoleService,
		Method:  "run",
		Payload: []byte(strings.TrimSpace(console.GetCode())),
		Id:      console.GetId(),
	}
	switch {
	case call.Mod == "":
		out.Note("no mod is running yet to take the line")
	case len(call.Payload) != 0:
		_ = running.Call(ctx, call)
	}
}
