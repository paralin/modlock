package devtools

import (
	"strings"
	"testing"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/src/wasm/ui"
)

// TestInput builds each kind of player input, defaulting the mod to newest.
func TestInput(t *testing.T) {
	// Check command, press and each change value kind, including zero values.
	text, number, on, choice := "", float32(0), false, uint32(0)
	change := func(mod string, event *ui.UiInputEvent) *modcli.Input {
		event.Node = "a"
		return &modcli.Input{Body: &modcli.Input_Change{Change: &modcli.Change{Mod: mod, Event: event}}}
	}
	for name, test := range map[string]struct {
		args inputArgs
		want *modcli.Input
	}{
		"command":     {inputArgs{Command: "/hello"}, &modcli.Input{Body: &modcli.Input_Command{Command: "/hello"}}},
		"press":       {inputArgs{Press: &pressArgs{Node: "a"}}, &modcli.Input{Body: &modcli.Input_Press{Press: &modcli.Press{Mod: "newest", Node: "a"}}}},
		"named press": {inputArgs{Press: &pressArgs{Mod: "duel", Node: "a", Action: "buy", Payload: "{}"}}, &modcli.Input{Body: &modcli.Input_Press{Press: &modcli.Press{Mod: "duel", Node: "a", Action: "buy", Payload: "{}"}}}},
		"empty text":  {inputArgs{Change: &changeArgs{Node: "a", Text: &text}}, change("newest", &ui.UiInputEvent{Value: &ui.UiInputEvent_Text{}})},
		"zero":        {inputArgs{Change: &changeArgs{Node: "a", Number: &number}}, change("newest", &ui.UiInputEvent{Value: &ui.UiInputEvent_Number{}})},
		"off":         {inputArgs{Change: &changeArgs{Node: "a", Mod: "duel", On: &on}}, change("duel", &ui.UiInputEvent{Value: &ui.UiInputEvent_On{}})},
		"first":       {inputArgs{Change: &changeArgs{Node: "a", Choice: &choice}}, change("newest", &ui.UiInputEvent{Value: &ui.UiInputEvent_Choice{}})},
	} {
		if got, err := test.args.input("newest"); err != nil || !got.EqualVT(test.want) {
			t.Errorf("%s: got %v, %v; want %v", name, got, err, test.want)
		}
	}
}

// TestInputRefuses names what a call without exactly one input or value lacks.
func TestInputRefuses(t *testing.T) {
	// Refuse zero or multiple input variants and zero or multiple change values.
	text, on := "a", true
	for name, test := range map[string]struct {
		args inputArgs
		want string
	}{
		"nothing":    {inputArgs{}, "command, press and change"},
		"two inputs": {inputArgs{Command: "/hello", Change: &changeArgs{On: &on}}, "command, press and change"},
		"no value":   {inputArgs{Change: &changeArgs{Node: "a"}}, "text, number, on and choice"},
		"two values": {inputArgs{Change: &changeArgs{Text: &text, On: &on}}, "text, number, on and choice"},
	} {
		if got, err := test.args.input("newest"); got != nil || err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: got %v, %v; want %q", name, got, err, test.want)
		}
	}
}
