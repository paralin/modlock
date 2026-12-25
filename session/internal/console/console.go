// Package console connects a session to the developer console of the game it
// launched, and gives the game its settings back when the session ends.
package console

import (
	"context"
	"sync"
	"time"

	"github.com/paralin/modlock/source2/vconsole"
)

// restoreWait bounds how long Stop waits for the game to take its settings back.
const restoreWait = 3 * time.Second

// Console is a session's connection to the launched game's console, from the
// wait for the game to the end of the session. A nil one is a session without a
// console.
type Console struct {
	// cancel ends a wait for a game that runs no commands yet.
	cancel context.CancelFunc
	// attempted is closed when that wait ends, once session is set.
	attempted chan struct{}
	// session is the connection, or nil when there is none.
	session *vconsole.Session
	// closing is Stop's work, which runs once.
	closing sync.Once
}

// Connect waits in the background for the game that listens at address,
// then passes the connection, or why there is none, to ready unless ready is
// nil. A stopped connection reports nothing.
func Connect(address string, ready func(*vconsole.Session, error)) *Console {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Console{cancel: cancel, attempted: make(chan struct{})}
	go func() {
		// Keep the connection before the attempt ends, so Stop closes it.
		session, err := vconsole.AttachWhenReady(ctx, address)
		c.session = session
		close(c.attempted)
		if ready != nil && ctx.Err() == nil {
			ready(session, err)
		}
	}()
	return c
}

// Stop ends a waiting attempt, or sets the game's settings back and closes the
// connection. The game keeps running. A later call returns once the first has
// finished.
func (c *Console) Stop() {
	if c == nil {
		return
	}
	c.closing.Do(func() {
		// End the attempt in progress.
		c.cancel()
		<-c.attempted
		if c.session == nil {
			return
		}

		// Give the game its settings back. A game that exited has saved them.
		ctx, done := context.WithTimeout(context.Background(), restoreWait)
		defer done()
		_, _ = c.session.Restore(ctx)
		_ = c.session.Close()
	})
}
