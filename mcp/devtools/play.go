package devtools

import (
	"cmp"
	"context"
	"strconv"
	"strings"
	"time"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/mcp"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/ui"
	"github.com/pkg/errors"
)

// evalWait is how long a mod may take to answer mod_eval by default.
const evalWait = 15 * time.Second

// evalArgs are mod_eval's arguments.
type evalArgs struct {
	// Code is the line to run.
	Code string `json:"code" doc:"The line of code."`
	// Mod is the mod to run it in, or empty for the one that started last.
	Mod string `json:"mod,omitempty" doc:"The mod to run it in. Default: the one that started last."`
	// TimeoutSeconds bounds the wait for the answer, or is zero for evalWait.
	TimeoutSeconds float64 `json:"timeout_seconds,omitempty" min:"0" max:"600" doc:"How long to wait for the answer. Default: 15."`
}

// modEval runs a line of code in a mod.
func (t *Tools) modEval(ctx context.Context, args evalArgs) (*mcp.Result, error) {
	// Find the mod.
	r, end, err := t.server.act(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	mod := cmp.Or(args.Mod, r.newestMod())
	if mod == "" {
		return nil, errors.New("no mod has started yet")
	}

	// Run the line and wait for what it shows.
	wait := evalWait
	if args.TimeoutSeconds != 0 {
		wait = seconds(args.TimeoutSeconds)
	}
	result, err := r.call(ctx, wait, &control.ModCall{
		Mod: mod, Service: "console", Method: "run", Payload: []byte(strings.TrimSpace(args.Code)),
	})
	if err != nil {
		return nil, err
	}

	// Say what a mod without a console is missing.
	if failure := result.GetError(); strings.Contains(failure, "serves no service") {
		return nil, errors.Errorf("%s has no console; only a mod written in Python has one", mod)
	} else if failure != "" {
		return nil, errors.New(failure)
	}
	return mcp.Text(strings.TrimRight(string(result.GetPayload()), "\n")), nil
}

// inputArgs are sandbox_input's arguments.
type inputArgs struct {
	// Command is a chat command, or empty.
	Command string `json:"command,omitempty" doc:"A chat command, such as /hello."`
	// Press is a button to press, or nil.
	Press *pressArgs `json:"press,omitempty" doc:"A button to press."`
	// Change is an input to change, or nil.
	Change *changeArgs `json:"change,omitempty" doc:"An input to change, in the sandbox only."`
}

// pressArgs name a button, or a press a layout's script sends.
type pressArgs struct {
	// Mod is the mod that shows it, or empty for the one that started last.
	Mod string `json:"mod,omitempty" doc:"The mod that shows it. Default: the one that started last."`
	// Node is the button's ID, or the layout's.
	Node string `json:"node" doc:"The button's id, or the layout's."`
	// Action names the press a layout's script sends.
	Action string `json:"action,omitempty" doc:"The name of the press a layout's script sends."`
	// Payload is the JSON a layout's press carries.
	Payload string `json:"payload,omitempty" doc:"The JSON text a layout's press carries."`
}

// changeArgs name an input and the value to give it.
type changeArgs struct {
	// Mod is the mod that shows it, or empty for the one that started last.
	Mod string `json:"mod,omitempty" doc:"The mod that shows it. Default: the one that started last."`
	// Node is the input's ID.
	Node string `json:"node" doc:"The input's id."`
	// Text is a text entry's text, or nil.
	Text *string `json:"text,omitempty" doc:"A text entry's text."`
	// Number is a slider's value, or nil.
	Number *float32 `json:"number,omitempty" doc:"A slider's value."`
	// On is a toggle's state, or nil.
	On *bool `json:"on,omitempty" doc:"A toggle's state."`
	// Choice is the index of a dropdown's option, or nil.
	Choice *uint32 `json:"choice,omitempty" doc:"The index of a dropdown's option."`
}

// sandboxInput passes a player's input to the mods.
func (t *Tools) sandboxInput(ctx context.Context, args inputArgs) (*mcp.Result, error) {
	// Read the input for the server that runs.
	r, end, err := t.server.act(ctx)
	if err != nil {
		return nil, err
	}
	defer end()
	input, err := args.input(r.newestMod())
	if err != nil {
		return nil, err
	}

	// Pass it on. A mod answers with its next frame.
	after := t.journal.sequence()
	if refused := r.input(ctx, input); refused != "" {
		return nil, errors.New(refused)
	}
	return mcp.Text("sent; what the mod does follows in mod_log after sequence " + strconv.FormatUint(after, 10)), nil
}

// input returns the one input given. It goes to the mod newest unless it names
// another.
func (a *inputArgs) input(newest string) (*modcli.Input, error) {
	// Collect every input given.
	var inputs []*modcli.Input
	if a.Command != "" {
		inputs = append(inputs, &modcli.Input{Body: &modcli.Input_Command{Command: a.Command}})
	}
	if press := a.Press; press != nil {
		inputs = append(inputs, &modcli.Input{Body: &modcli.Input_Press{Press: &modcli.Press{
			Mod: cmp.Or(press.Mod, newest), Node: press.Node, Action: press.Action, Payload: press.Payload,
		}}})
	}
	if a.Change != nil {
		change, err := a.Change.input(newest)
		if err != nil {
			return nil, err
		}
		inputs = append(inputs, change)
	}

	// Take the only one.
	if len(inputs) != 1 {
		return nil, errors.New("give exactly one of command, press and change")
	}
	return inputs[0], nil
}

// input returns the change as the player's input.
func (c *changeArgs) input(newest string) (*modcli.Input, error) {
	// Read the value given, counting them.
	event := &ui.UiInputEvent{Node: c.Node}
	values := 0
	if c.Text != nil {
		event.Value = &ui.UiInputEvent_Text{Text: *c.Text}
		values++
	}
	if c.Number != nil {
		event.Value = &ui.UiInputEvent_Number{Number: *c.Number}
		values++
	}
	if c.On != nil {
		event.Value = &ui.UiInputEvent_On{On: *c.On}
		values++
	}
	if c.Choice != nil {
		event.Value = &ui.UiInputEvent_Choice{Choice: *c.Choice}
		values++
	}

	// A change has exactly one.
	if values != 1 {
		return nil, errors.New("give a change exactly one of text, number, on and choice")
	}
	return &modcli.Input{Body: &modcli.Input_Change{Change: &modcli.Change{Mod: cmp.Or(c.Mod, newest), Event: event}}}, nil
}
