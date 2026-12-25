package play

import (
	"context"
	"errors"
	"flag"
	"os"
	"strings"
	"testing"

	"github.com/aperturerobotics/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
)

// blockingServer is a stand-in server that runs until it is stopped, or until
// failed says why it ended by itself.
type blockingServer struct {
	standInServer
	stopped chan struct{}
	failed  chan error
}

func (s *blockingServer) Wait() error {
	select {
	case <-s.stopped:
		return nil
	case err := <-s.failed:
		return err
	}
}

func (s *blockingServer) Stop() {
	if s.stops.Add(1) == 1 {
		close(s.stopped)
	}
}

// runWithInput runs a session of running on a program's input, given as lines,
// which closes after them only when closes is set.
func runWithInput(t *testing.T, running *blockingServer, lines string, closes bool) error {
	// Give the command a pipe as its input.
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin := os.Stdin
	os.Stdin = read
	defer func() { os.Stdin = stdin }()
	if _, err := write.WriteString(lines); err != nil {
		t.Fatal(err)
	}
	if closes {
		_ = write.Close()
	} else {
		t.Cleanup(func() { _ = write.Close() })
	}

	// Run the session without friends or a game.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := cli.NewContext(nil, flag.NewFlagSet("play", flag.ContinueOnError), nil)
	c.Context = ctx
	out := &output.Printer{JSON: true}
	return run(c, out, running, gather(c, out), nil)
}

// TestRunEndsWithItsInput passes a program's lines to the mods, then stops the
// server when its input closes, since a program cannot always interrupt it.
func TestRunEndsWithItsInput(t *testing.T) {
	running := &blockingServer{stopped: make(chan struct{})}
	lines := `{"command":"/hello"}` + "\n" + `{"console":{"mod":"arena","code":"1 + 1"}}` + "\n"
	if err := runWithInput(t, running, lines, true); err != nil {
		t.Errorf("a session whose input closed gave %v", err)
	}
	if running.inputs.Load() != 1 || running.calls.Load() != 1 {
		t.Errorf("%d inputs and %d console lines, want one of each", running.inputs.Load(), running.calls.Load())
	}
}

// TestRunReportsAServerThatEnds returns why a server ended by itself.
func TestRunReportsAServerThatEnds(t *testing.T) {
	broken := errors.New("broken")
	running := &blockingServer{stopped: make(chan struct{}), failed: make(chan error, 1)}
	running.failed <- broken
	err := runWithInput(t, running, "", false)
	if !errors.Is(err, broken) || !strings.Contains(err.Error(), "the server stopped") {
		t.Errorf("a server that ended gave %v", err)
	}
}

// TestGatherChoosesWhoPlays follows this PC's controllers for a session alone,
// and every player's interface for one with friends.
func TestGatherChoosesWhoPlays(t *testing.T) {
	for _, test := range []struct {
		flag   string
		guests bool
	}{{"", false}, {"host", true}, {"lobby", true}} {
		// Read the flag as play does.
		flags := flag.NewFlagSet("play", flag.ContinueOnError)
		flags.Bool("host", test.flag == "host", "")
		flags.Bool("lobby", test.flag == "lobby", "")
		c := cli.NewContext(nil, flags, nil)
		c.Context = t.Context()
		out := &output.Printer{Brief: true}
		players := gather(c, out)
		if (players.guests != nil) != test.guests || (players.alone != nil) == test.guests {
			t.Fatalf("--%s gathered %+v", test.flag, players)
		}

		// Guests see who joined before they came.
		if test.guests {
			out.Host(joined("Ada"))
			if state := players.guests.screens.Snapshot(); len(state) == 0 {
				t.Errorf("--%s kept nothing for the guests", test.flag)
			}
		}
	}
}
