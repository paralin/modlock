package output_test

import (
	"strings"
	"testing"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/cmd/modlock/internal/output/outputtest"
	"github.com/paralin/modlock/src/host_app/control"
)

// TestMarkFitsItsReader prints a mark's symbol for a person, a plain sentence
// in brief output unless something is wrong, and a note for a program.
func TestMarkFitsItsReader(t *testing.T) {
	for _, test := range []struct {
		out  *output.Printer
		mark output.Mark
		want string
	}{
		{&output.Printer{}, output.Done, "  ✓ the mod started"},
		{&output.Printer{Brief: true}, output.Done, "The mod started"},
		{&output.Printer{Brief: true}, output.Warning, "! the mod started"},
		{&output.Printer{Brief: true}, output.Failure, "✗ the mod started"},
		{&output.Printer{JSON: true}, output.Warning, `{"note":"the mod started"}`},
	} {
		printed, _ := outputtest.Capture(t, func() (string, error) {
			test.out.Mark(test.mark, "the mod started")
			return "", nil
		})
		if printed != test.want+"\n" {
			t.Errorf("printed %q, want %q", printed, test.want)
		}
	}
}

// TestHostReachesEveryWatcher passes a server's event to each watcher whether
// a person or a program reads the output, and keeps the mod that started last.
func TestHostReachesEveryWatcher(t *testing.T) {
	started := &control.HostEvent{Body: &control.HostEvent_Started{Started: &control.ModStarted{Mod: "arena"}}}
	for _, json := range []bool{false, true} {
		seen := 0
		out := &output.Printer{JSON: json}
		for range 2 {
			out.Tap(func(event *modcli.Event) {
				if event.GetHost().GetStarted().GetMod() == "arena" {
					seen++
				}
			})
		}
		printed, _ := outputtest.Capture(t, func() (string, error) {
			out.Host(started)
			return "", nil
		})
		if seen != 2 || out.Started() != "arena" || strings.HasPrefix(printed, "{") != json {
			t.Errorf("json %v: %d watchers saw it, %q takes console lines, printed %q", json, seen, out.Started(), printed)
		}
	}
}
