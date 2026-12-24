package session

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/paralin/modlock/source2/vconsole"
	"github.com/pkg/errors"
)

// restoreWait bounds how long a stopping session waits for the game to take
// its settings back.
const restoreWait = 3 * time.Second

// clientOptions returns the options that launch the Deadlock client into the
// session's server, and the port of its console, or zero without one. Only a
// session that asks for the console launches the client insecure, which keeps
// the player out of matchmaking until they restart the game.
func clientOptions(config Config) ([]string, int, error) {
	// Open the game's console when asked.
	options := []string{"-console", "-condebug"}
	port := 0
	if config.VConsole {
		port = config.VConsolePort
		if port == 0 {
			var err error
			if port, err = vconsole.FreePort(); err != nil {
				return nil, 0, err
			}
		}
		options = append(options, vconsole.Options(port)...)
	}

	// Join the server.
	return append(options, "+connect", "127.0.0.1:"+strconv.Itoa(int(config.Host.Port))), port, nil
}

// launchClient launches the Deadlock client into the server through starter
// and, when config asks for its console, connects to it in the background.
func (s *Session) launchClient(ctx context.Context, config Config, starter vconsole.Starter) error {
	options, port, err := clientOptions(config)
	if err != nil {
		return err
	}
	if err := starter.LaunchDeadlock(ctx, options...); err != nil {
		return errors.Wrap(err, "launch Deadlock")
	}
	if port != 0 {
		s.console.connect(vconsole.LocalAddress(port), config.VConsoleReady)
	}
	return nil
}

// clientConsole holds a session's connection to the launched game's console.
type clientConsole struct {
	// mu guards the fields below.
	mu sync.Mutex
	// stopped is set once the session stops, after which none connects.
	stopped bool
	// cancel ends a connection attempt still waiting for the game.
	cancel context.CancelFunc
	// attempted is closed when the attempt ends.
	attempted chan struct{}
	// session is the connection, or nil until the game runs commands.
	session *vconsole.Session
}

// connect waits in the background for the game that listens at address, then
// passes the connection, or why there is none, to ready unless ready is nil.
func (c *clientConsole) connect(address string, ready func(*vconsole.Session, error)) {
	// Start no attempt that nothing would end.
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stopped {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	attempted := make(chan struct{})
	c.cancel, c.attempted = cancel, attempted
	go func() {
		// Keep the connection before the attempt ends, so stop closes it.
		session, err := vconsole.AttachWhenReady(ctx, address)
		c.mu.Lock()
		c.session = session
		c.mu.Unlock()
		close(attempted)
		if ready != nil && ctx.Err() == nil {
			ready(session, err)
		}
	}()
}

// stop ends a waiting attempt, or sets the game's settings back and closes the
// connection. The game keeps running. A later call returns once the first has
// finished.
func (c *clientConsole) stop() {
	// Let no attempt start, and end the one in progress.
	c.mu.Lock()
	c.stopped = true
	cancel, attempted := c.cancel, c.attempted
	c.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-attempted

	// Give the game its settings back. A game that exited has saved them.
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session == nil {
		return
	}
	ctx, done := context.WithTimeout(context.Background(), restoreWait)
	defer done()
	_, _ = c.session.Restore(ctx)
	_ = c.session.Close()
	c.session = nil
}
