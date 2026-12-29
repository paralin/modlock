package preview

import (
	"context"
	"sync"
	"time"

	"github.com/aperturerobotics/go-websocket"
	"github.com/paralin/modlock/cli"
)

// frameGap is the least time between two messages on one socket, so a mod
// that changes its interface every frame sends the page its newest screen
// instead of a queue of them.
const frameGap = 50 * time.Millisecond

// socket is one open page's connection.
type socket struct {
	// conn carries states to the page and inputs from it.
	conn *websocket.Conn
	// input passes the page's input to the mods.
	input Input
	// noted holds a value from each new note until send sees it.
	noted chan struct{}

	// mu guards note.
	mu sync.Mutex
	// note is the answer to the page's last input, or empty.
	note string
}

// receive passes each input the page sends to the mods, keeping the answer for
// its next state, until the page goes away. It skips a message that is not an
// input.
func (s *socket) receive(ctx context.Context) {
	for {
		// Read one input.
		_, data, err := s.conn.Read(ctx)
		if err != nil {
			return
		}
		in := &cli.Input{}
		if in.UnmarshalJSON(data) != nil {
			continue
		}

		// Keep the answer and wake send.
		s.setNote(s.input(ctx, in))
		select {
		case s.noted <- struct{}{}:
		default:
		}
	}
}

// send sends each state that current returns until the page goes away.
// current also returns channels that close when the state or the screen
// changes.
func (s *socket) send(ctx context.Context, current func() (*cli.Preview, <-chan struct{}, <-chan struct{})) {
	for {
		// Send the current state with the answer to the last input.
		preview, changed, drawn := current()
		s.mu.Lock()
		preview.Note = s.note
		s.mu.Unlock()
		data, err := preview.MarshalJSON()
		if err != nil || s.conn.Write(ctx, websocket.MessageText, data) != nil {
			return
		}

		// Wait for a change, then let the page draw before the next message. An
		// answer belongs to the state it was given in.
		select {
		case <-changed:
			s.setNote("")
		case <-drawn:
		case <-s.noted:
		case <-ctx.Done():
			return
		}
		select {
		//gostyle:timer backoff
		case <-time.After(frameGap):
		case <-ctx.Done():
			return
		}
	}
}

// setNote replaces the note.
func (s *socket) setNote(note string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.note = note
}
