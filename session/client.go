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

// JoinOptions returns the options that launch the Deadlock client into the
// server at address, with more before the ones that join. They keep the client
// secure, so the player can still queue for a match.
func JoinOptions(address string, more ...string) []string {
	return append(append([]string{"-console", "-condebug"}, more...), "+connect", address)
}

// clientOptions returns the options that launch the Deadlock client into the
// session's server, and the port of its console, or zero without one. Only a
// session that asks for the console launches the client insecure, which keeps
// the player out of matchmaking until they restart the game.
func clientOptions(config Config) ([]string, int, error) {
	// Join the session's server.
	address := "127.0.0.1:" + strconv.Itoa(int(config.Host.Port))
	if !config.VConsole {
		return JoinOptions(address), 0, nil
	}

	// Open the game's console.
	port := config.VConsolePort
	if port == 0 {
		var err error
		if port, err = vconsole.FreePort(); err != nil {
			return nil, 0, err
		}
	}
	return JoinOptions(address, vconsole.Options(port)...), port, nil
}

// play launches the Deadlock client through starter, and connects to its
// console when config asks for it, at the session's first ready server. Later
// ones, a session that is ending and one that launches no client do nothing.
func (s *Session) play(ctx context.Context, config Config, starter vconsole.Starter) error {
	// Take the session's one launch.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.phase != starting {
		return nil
	}
	s.phase = playing
	if !config.Launch || config.WithoutGame {
		return nil
	}

	// Launch the client into the server.
	options, port, err := clientOptions(config)
	if err != nil {
		return err
	}
	if err := starter.LaunchDeadlock(ctx, options...); err != nil {
		return errors.Wrap(err, "launch Deadlock")
	}
	if port != 0 {
		s.console = connectConsole(vconsole.LocalAddress(port), config.VConsoleReady)
	}
	return nil
}

// clientConsole is a session's connection to the launched game's console, from
// the wait for the game to the end of the session. A nil one is a session
// without a console.
type clientConsole struct {
	// cancel ends a wait for a game that runs no commands yet.
	cancel context.CancelFunc
	// attempted is closed when that wait ends, once session is set.
	attempted chan struct{}
	// session is the connection, or nil when there is none.
	session *vconsole.Session
	// closing is stop's work, which runs once.
	closing sync.Once
}

// connectConsole waits in the background for the game that listens at address,
// then passes the connection, or why there is none, to ready unless ready is
// nil. A stopped connection reports nothing.
func connectConsole(address string, ready func(*vconsole.Session, error)) *clientConsole {
	ctx, cancel := context.WithCancel(context.Background())
	c := &clientConsole{cancel: cancel, attempted: make(chan struct{})}
	go func() {
		// Keep the connection before the attempt ends, so stop closes it.
		session, err := vconsole.AttachWhenReady(ctx, address)
		c.session = session
		close(c.attempted)
		if ready != nil && ctx.Err() == nil {
			ready(session, err)
		}
	}()
	return c
}

// stop ends a waiting attempt, or sets the game's settings back and closes the
// connection. The game keeps running. A later call returns once the first has
// finished.
func (c *clientConsole) stop() {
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
