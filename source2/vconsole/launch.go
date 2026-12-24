package vconsole

import (
	"context"
	"net"
	"strconv"
	"time"

	"github.com/pkg/errors"
)

// Starter starts the game with command-line options and returns without
// waiting for it. session.Steam starts Deadlock through Steam, natively on
// Windows and through Proton on Linux.
type Starter interface {
	// LaunchDeadlock starts Deadlock with options and does not wait for it.
	LaunchDeadlock(ctx context.Context, options ...string) error
}

// Launch is a game to start and connect to.
type Launch struct {
	// Starter starts the game.
	Starter Starter
	// Port is the port the game's console listens on, or zero for a free one.
	Port int
	// Options are further command-line options, such as +connect.
	Options []string
}

const (
	// launchWait is how long a started game may take to open its console and
	// then to run its first command.
	launchWait = 5 * time.Minute
	// retryPause spaces out the attempts to reach a starting game.
	retryPause = 250 * time.Millisecond
)

// Options returns the command-line options that make the game listen on port.
// They start it insecure, so it cannot join a secured server until it
// restarts.
func Options(port int) []string {
	return []string{"-insecure", "-vconport", strconv.Itoa(port)}
}

// FreePort returns a TCP port no program holds. It looks on every interface
// because the game binds there, and a game whose port is taken shows an error
// and exits.
func FreePort() (int, error) {
	listener, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		return 0, errors.Wrap(err, "find a free port")
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

// Start starts the game and returns a session once the game runs commands. A
// session that cannot connect leaves the game running.
func Start(ctx context.Context, launch Launch) (*Session, error) {
	// Choose the port and start the game.
	port := launch.Port
	if port == 0 {
		free, err := FreePort()
		if err != nil {
			return nil, err
		}
		port = free
	}
	if err := launch.Starter.LaunchDeadlock(ctx, append(Options(port), launch.Options...)...); err != nil {
		return nil, err
	}
	return AttachWhenReady(ctx, LocalAddress(port))
}

// LocalAddress returns the address of a port on this computer.
func LocalAddress(port int) string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

// AttachWhenReady connects to a game that is starting up, once it listens at
// address, a host with an optional port, and runs commands. It keeps the game
// drawing behind other windows.
func AttachWhenReady(ctx context.Context, address string) (*Session, error) {
	// Try until the game listens.
	address = withPort(address)
	ctx, cancel := context.WithTimeoutCause(ctx, launchWait, errors.Errorf(
		"no game opened its console at %s within %s; quit Deadlock if it was already running, since Steam then ignores new options", address, launchWait))
	defer cancel()
	var client *Client
	for {
		var err error
		if client, err = Dial(ctx, address); err == nil {
			break
		}
		if pause(ctx, retryPause) != nil {
			return nil, context.Cause(ctx)
		}
	}

	// The console answers before the game runs its first frame.
	if _, err := client.Ping(ctx); err != nil {
		_ = client.Close()
		if ctx.Err() != nil {
			err = context.Cause(ctx)
		}
		return nil, err
	}

	// A game that joins a server as it starts stops running commands while it
	// loads the map, so try again until it takes one.
	session := NewSession(client)
	for {
		err := session.KeepRendering(ctx)
		if err == nil {
			return session, nil
		}
		if !errors.Is(err, errStalled) {
			_ = session.Close()
			if ctx.Err() != nil {
				err = context.Cause(ctx)
			}
			return nil, err
		}
	}
}

// withPort returns address, a host with an optional port, with the default
// port when it names none.
func withPort(address string) string {
	if _, _, err := net.SplitHostPort(address); err != nil {
		return net.JoinHostPort(address, strconv.Itoa(DefaultPort))
	}
	return address
}

// Attach connects to a running game's console at address, a host with an
// optional port, and keeps the game drawing behind other windows.
func Attach(ctx context.Context, address string) (*Session, error) {
	// Connect to the game.
	address = withPort(address)
	client, err := Dial(ctx, address)
	if err != nil {
		return nil, errors.Wrapf(err, "reach the game's console at %s", address)
	}

	// Keep it drawing.
	session := NewSession(client)
	if err := session.KeepRendering(ctx); err != nil {
		_ = client.Close()
		return nil, err
	}
	return session, nil
}
