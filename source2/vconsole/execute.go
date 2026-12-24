package vconsole

import (
	"context"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/errors"
)

// SendCommand runs console text without waiting for its output.
func (c *Client) SendCommand(commands string) error {
	// Refuse text the engine would drop.
	if err := checkCommands(commands); err != nil {
		return err
	}

	// Send it with the version the game described itself with.
	c.mu.RLock()
	version := c.version
	c.mu.RUnlock()
	return c.send(Packet{Tag: TagCommand, Version: version, Payload: append([]byte(commands), 0)})
}

// markerPrefix starts the text that marks the end of a command's output.
const markerPrefix = "__vconsole_end_"

// Execution is how Execute collects a command's output.
type Execution struct {
	// Timeout bounds the whole call, or is zero for DefaultTimeout.
	Timeout time.Duration
	// Quiet keeps collecting after the command ends until no line arrives for
	// this long, for a command that finishes in a later frame, such as a map
	// load. Zero stops when the command ends.
	Quiet time.Duration
}

// Output is what a command printed.
type Output struct {
	// Lines are the lines logged while it ran. The game does not say which
	// command a line came from, so other lines can be among them.
	Lines []Line
	// Completed is set when the game ran the command before the timeout.
	Completed bool
	// Cut is set when the timeout came before the output went quiet.
	Cut bool
}

// Execute runs console text and collects its output. It follows the text with
// an echo of a unique marker, whose line ends the output. Calls take turns.
func (c *Client) Execute(ctx context.Context, commands string, how Execution) (*Output, error) {
	// Take a turn.
	if err := checkCommands(commands); err != nil {
		return nil, err
	}
	end, err := c.take(ctx, c.turn)
	if err != nil {
		return nil, err
	}
	defer end()

	// Send the text, then the marker apart from it, so an open quote in the
	// text cannot swallow the marker.
	wake, unwatch := c.log.watch()
	defer unwatch()
	seen := c.log.Last()
	mark := c.newMarker()
	if strings.TrimSpace(commands) != "" {
		if err := c.SendCommand(commands); err != nil {
			return nil, err
		}
	}
	if err := c.SendCommand(mark.command()); err != nil {
		return nil, err
	}
	return c.collect(ctx, wake, seen, mark, how)
}

// take waits for a turn while the connection is open, and returns the function
// that ends it. turn holds a value while a turn is taken.
func (c *Client) take(ctx context.Context, turn chan struct{}) (func(), error) {
	select {
	case turn <- struct{}{}:
		return func() { <-turn }, nil
	case <-c.done:
		return nil, c.Err()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// collect returns the lines after seen up to the one mark ends the output
// with, and then until the log goes quiet when how asks for it. wake receives
// after lines arrive.
func (c *Client) collect(ctx context.Context, wake <-chan struct{}, seen uint64, mark marker, how Execution) (*Output, error) {
	// Bound the wait.
	timeout := how.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}

	//gostyle:timer deadline
	limit := time.NewTimer(timeout)
	defer limit.Stop()
	var quiet <-chan time.Time
	output := &Output{}
	for {
		// Take the lines that arrived.
		lines := c.log.after(seen)
		for _, line := range lines {
			seen = line.Sequence
			if output.Completed || !c.endsOutput(line, mark) {
				output.Lines = append(output.Lines, line)
				continue
			}
			output.Completed = true
			if how.Quiet <= 0 {
				return output, nil
			}
		}
		if output.Completed && len(lines) != 0 {
			//gostyle:timer deadline
			quiet = time.After(how.Quiet)
		}

		// Wait for more.
		select {
		case <-wake:
		case <-quiet:
			return output, nil
		case <-limit.C:
			output.Cut = output.Completed
			return output, nil
		case <-c.done:
			// Lines can arrive with the end of the connection.
			if c.log.Last() == seen {
				return nil, c.Err()
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// marker is the text that ends a command's output.
type marker struct {
	// text is unique to the command.
	text string
	// noEcho is set for a game without echo.
	noEcho bool
}

// newMarker returns a marker for the next command.
func (c *Client) newMarker() marker {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return marker{text: markerPrefix + strconv.FormatUint(rand.Uint64(), 36) + "__", noEcho: c.noEcho}
}

// command returns the console text that prints the marker. A game without echo
// prints it in its complaint about an unknown command.
func (m marker) command() string {
	if m.noEcho {
		return m.text
	}
	return "echo " + m.text
}

// endsOutput reports whether line is the marker's. In a game without echo, the
// complaint about echo stands in for the first marker, and the complaint about
// the marker itself for later ones.
func (c *Client) endsOutput(line Line, mark marker) bool {
	unknown, complaint := unknownCommand(line.Text)
	switch {
	case mark.noEcho:
		return complaint && unknown == mark.text
	case complaint && unknown == "echo":
		c.mu.Lock()
		defer c.mu.Unlock()
		c.noEcho = true
		return true
	default:
		return line.ChannelID == consoleChannel && line.Text == mark.text
	}
}

// Frame waits until the game has run every earlier command and one more of its
// frames has begun. The game takes commands once a frame.
func (c *Client) Frame(ctx context.Context) error {
	output, err := c.Execute(ctx, "", Execution{})
	if err != nil {
		return err
	}
	if !output.Completed {
		return errStalled
	}
	return nil
}

// errStalled reports a game that ran no command in time.
var errStalled = errors.New("the game ran no command in time; it takes commands only while its window draws frames")

// WaitForLine returns the newest line filter chooses, waiting for one to
// arrive when the log holds none.
func (c *Client) WaitForLine(ctx context.Context, filter Filter) (Line, error) {
	// Watch before looking, so no line arrives between the two.
	wake, unwatch := c.log.watch()
	defer unwatch()
	for {
		if lines := c.log.Newest(1, filter); len(lines) != 0 {
			return lines[0], nil
		}
		select {
		case <-wake:
		case <-c.done:
			if lines := c.log.Newest(1, filter); len(lines) != 0 {
				return lines[0], nil
			}
			return Line{}, c.Err()
		case <-ctx.Done():
			return Line{}, ctx.Err()
		}
	}
}
