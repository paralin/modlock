package play

import (
	"bufio"
	"context"
	"encoding/base64"
	"io"
	"strings"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/pkg/errors"
)

// maxLine is the most bytes a line of input may hold, as a message on the
// control link may.
const maxLine = 10 << 20

// consoleService is the service of a mod whose "run" method runs a line at its
// language's console and returns what it printed.
const consoleService = "console"

// readInput passes each line of the input to the mods until the input ends,
// which ends the run when a program writes it: a program cannot send Ctrl-C to
// a Windows process.
func (r *run) readInput(ctx context.Context) {
	reader := bufio.NewReader(r.Input)
	for {
		line, long, err := readLine(reader)
		if long {
			r.send(report.Text("the input line is longer than 10 MB, so no mod received it"))
		} else if err == nil || line != "" {
			r.input(ctx, line)
		}
		if err != nil {
			break
		}
	}
	if r.Program {
		close(r.closed)
	}
}

// readLine reads one line without its end. A line over maxLine is read to its
// end and dropped, and reported as long. The error is the input's end.
func readLine(reader *bufio.Reader) (string, bool, error) {
	var line []byte
	for long := false; ; {
		part, err := reader.ReadSlice('\n')
		if long = long || len(line)+len(part) > maxLine; long {
			line = nil
		} else {
			line = append(line, part...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil && err != io.EOF {
			return "", long, err
		}
		return strings.TrimSuffix(strings.TrimSuffix(string(line), "\n"), "\r"), long, err
	}
}

// input takes one line of the input. A person types a command, or a line for a
// mod's console after ">". A program sends a cli.Input as JSON.
func (r *run) input(ctx context.Context, line string) {
	// Read the line.
	in := &cli.Input{Body: &cli.Input_Command{Command: line}}
	if code, console := strings.CutPrefix(strings.TrimSpace(line), ">"); console {
		in = &cli.Input{Body: &cli.Input_Console{Console: &cli.ConsoleLine{Code: code}}}
	}
	if r.Program {
		in = &cli.Input{}
		if err := in.UnmarshalJSON([]byte(line)); err != nil {
			r.send(report.Text("the input is not a cli.Input: " + err.Error()))
			return
		}
	}

	// Say why no mod took it.
	if err := r.deliver(ctx, in); err != nil && ctx.Err() == nil {
		r.send(report.Text(err.Error()))
	}
}

// deliver passes in to the game, or a console line to its mod, and returns why
// no mod took it.
func (r *run) deliver(ctx context.Context, in *cli.Input) error {
	// Pass on the player's input.
	playing := r.playing.Load()
	if playing == nil {
		return errors.New("the preview passes input to the mods once they run")
	}
	console := in.GetConsole()
	if console == nil {
		return (*playing).Deliver(ctx, in)
	}

	// Run a console line in its mod, or in the one that started last.
	call := &control.ModCall{
		Mod:     console.GetMod(),
		Service: consoleService,
		Method:  "run",
		Payload: []byte(strings.TrimSpace(console.GetCode())),
		Id:      console.GetId(),
	}
	if started := r.started.Load(); call.Mod == "" && started != nil {
		call.Mod = *started
	}
	if call.Mod == "" {
		return errors.New("no mod is running yet to take the line")
	}
	if len(call.Payload) == 0 {
		return nil
	}
	return (*playing).Call(ctx, call)
}

// commandLine is the console command the player's game would send for in: a
// press as the game's button or layout script sends it, with a layout's
// payload in base64url, or a typed command, whose leading slash is optional
// as in chat. It is empty for an empty command and for input that no console
// command carries.
func commandLine(in *cli.Input) string {
	// Send a typed command as it is, and a press without an action as one.
	press := in.GetPress()
	switch {
	case press == nil:
		return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(in.GetCommand()), "/"))
	case press.GetAction() == "":
		return "modlockpress " + press.GetMod() + " " + press.GetNode()
	}

	// Send an action with its payload in base64url.
	line := "modlockaction " + press.GetMod() + " " + press.GetNode() + " " + press.GetAction()
	if payload := press.GetPayload(); payload != "" {
		line += " " + base64.RawURLEncoding.EncodeToString([]byte(payload))
	}
	return line
}
