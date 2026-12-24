package mcp

import (
	"bufio"
	"context"
	"io"
	"sync"
	"time"

	"github.com/pkg/errors"
)

// maxMessage is the longest message the server reads.
const maxMessage = 4 << 20

// closeGrace is how long the calls in progress may take to finish after the
// client closes its end.
const closeGrace = 5 * time.Second

// ServeStdio answers the messages on in, one per line, with one line each on
// out, until in ends or ctx does. Requests run beside one another, so a slow
// tool holds up no other. It returns once every call has.
func (s *Server) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c := &stdio{server: s, out: out, cancel: cancel, calls: map[string]context.CancelFunc{}}

	// Read lines on a goroutine of their own, since nothing interrupts a read
	// of standard input.
	lines := make(chan []byte)
	ended := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(in)
		scanner.Buffer(nil, maxMessage)
		for scanner.Scan() {
			select {
			case lines <- append([]byte(nil), scanner.Bytes()...):
			case <-ctx.Done():
				return
			}
		}
		ended <- errors.Wrap(scanner.Err(), "read the client's messages")
	}()

	// Take each line until the client leaves.
	for {
		select {
		case line := <-lines:
			c.take(ctx, line)
			continue
		case err := <-ended:
			grace := time.AfterFunc(closeGrace, cancel)
			defer grace.Stop()
			c.running.Wait()
			return err
		case <-ctx.Done():
			c.running.Wait()
			return nil
		}
	}
}

// stdio is one client on standard input and output.
type stdio struct {
	server *Server
	// cancel ends every call, once nobody reads the answers.
	cancel context.CancelFunc
	// running counts the calls in progress.
	running sync.WaitGroup

	// mu keeps answers whole and guards calls.
	mu  sync.Mutex
	out io.Writer
	// calls cancels each request in progress, by its ID as sent.
	calls map[string]context.CancelFunc
}

// take starts the request in line, or acts on a notification. Every request
// before a cancellation has started when it arrives.
func (c *stdio) take(ctx context.Context, line []byte) {
	// Skip a blank line, and refuse what is no request.
	if len(line) == 0 {
		return
	}
	r, refusal := parse(line)
	if refusal != nil {
		c.write(refusal)
	}
	if r == nil {
		return
	}
	id := string(r.ID)
	if r.notification() {
		if r.Method == "notifications/cancelled" {
			c.mu.Lock()
			defer c.mu.Unlock()
			if cancel := c.calls[string(r.params.RequestID)]; cancel != nil {
				cancel()
			}
		}
		return
	}

	// Run it beside the others.
	ctx, cancel := context.WithCancel(ctx)
	c.mu.Lock()
	_, taken := c.calls[id]
	if !taken {
		c.calls[id] = cancel
	}
	c.mu.Unlock()
	if taken {
		cancel()
		c.write(fail(r.ID, codeInvalidRequest, "a request with this id is still running"))
		return
	}
	c.running.Go(func() {
		defer cancel()
		answer := c.server.answer(ctx, r)
		c.mu.Lock()
		delete(c.calls, id)
		c.mu.Unlock()

		// A canceled request takes no answer.
		if ctx.Err() == nil {
			c.write(answer)
		}
	})
}

// write sends one answer, and ends the session when the client is gone.
func (c *stdio) write(answer *response) {
	line := append(answer.encode(), '\n')
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.out.Write(line); err != nil {
		c.cancel()
	}
}
