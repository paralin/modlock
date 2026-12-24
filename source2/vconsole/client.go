// Package vconsole drives a running Source 2 game over VConsole2, the TCP
// protocol of the engine's own developer console. It runs console commands,
// follows the game's log, reads its variables, moves the camera and takes
// screenshots with the interface in them. Nothing is loaded into the game.
//
// The engine listens only when it starts with -insecure or -tools, and an
// insecure game cannot join a secured server until it restarts. The protocol
// has no authentication, so anyone who reaches the port controls the game.
//
// A game serves one client at a time, and replays its variables and log to
// each, so hold one Client rather than dialing for each command.
package vconsole

import (
	"context"
	"encoding/binary"
	"maps"
	"math/rand/v2"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pkg/errors"
)

// DefaultPort is the port the engine listens on unless -vconport names
// another.
const DefaultPort = 29000

const (
	// firstPacketWait is how long a dialed game may take to describe itself.
	// It accepts a connection it has no slot for and then says nothing.
	firstPacketWait = 15 * time.Second
	// historyQuiet is how long the replayed log may pause before Dial takes
	// it to have ended without the line that says so.
	historyQuiet = 2 * time.Second
	// writeWait is how long the game may take to accept a packet.
	writeWait = 10 * time.Second
	// DefaultTimeout is how long a command may take when its caller sets no
	// limit.
	DefaultTimeout = 15 * time.Second
)

// ErrNoSlot reports a game that accepted the connection but serves another
// client.
var ErrNoSlot = errors.New("the game accepted the connection but sent nothing; another console, such as vconsole2.exe, may hold its only slot")

// errClosed is why a connection this side closed ended.
var errClosed = errors.New("the console connection was closed")

// Info describes the game a client reached.
type Info struct {
	// Executable is the game's executable without its extension.
	Executable string
	// GameDir is the game's content directory, such as citadel.
	GameDir string
}

// Client is a connection to a game's console. Its methods may be called from
// any goroutine; commands take turns.
type Client struct {
	// conn is the connection.
	conn net.Conn
	// log keeps the game's newest lines.
	log Log
	// turn holds a value while a command collects its output, since the game
	// does not say which command a line came from.
	turn chan struct{}
	// ready is closed at the game's first TagInfo.
	ready chan struct{}
	// replayed is closed at the last line the game replayed.
	replayed chan struct{}
	// done is closed when the connection ends.
	done chan struct{}

	// sending keeps packets whole.
	sending sync.Mutex

	// mu guards the fields below.
	mu sync.RWMutex
	// info describes the game.
	info Info
	// version is the version its commands carry.
	version uint16
	// channels names the log channels by ID.
	channels map[uint32]string
	// vars holds the variables and commands by lowercase name.
	vars map[string]ConVar
	// mapName is the map the game last said it runs.
	mapName string
	// pongs and pictures are the replies awaited, by what identifies them.
	pongs    map[string]chan struct{}
	pictures map[uint64]chan []byte
	// history tracks the replayed log.
	history history
	// noEcho is set for a game without echo, whose complaint about an unknown
	// command then marks the end of a command's output.
	noEcho bool
	// invalid counts packets that did not parse, and lastInvalid says why the
	// newest did not.
	invalid     int
	lastInvalid string
	// err is why the connection ended.
	err error
}

// Dial connects to the game listening at address, a host and port, and returns
// once the game has described itself and replayed its log. It returns ErrNoSlot
// when the game serves another client.
func Dial(ctx context.Context, address string) (*Client, error) {
	return dial(ctx, address, firstPacketWait, historyQuiet)
}

// dial is Dial with its waits given.
func dial(ctx context.Context, address string, first, quiet time.Duration) (*Client, error) {
	// Connect, and read from then on.
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	client := newClient(conn)
	wake, unwatch := client.log.watch()
	defer unwatch()
	go client.read()

	// Wait for the game to describe itself, then for the replayed log to end,
	// so no command mistakes an old line for its output.
	if err = client.awaitInfo(ctx, first); err == nil {
		err = client.awaitReplay(ctx, wake, quiet)
	}
	if err != nil {
		client.end(err)
		return nil, err
	}
	return client, nil
}

// newClient returns a client over conn that has read nothing yet.
func newClient(conn net.Conn) *Client {
	return &Client{
		conn:     conn,
		turn:     make(chan struct{}, 1),
		ready:    make(chan struct{}),
		replayed: make(chan struct{}),
		done:     make(chan struct{}),
		version:  DefaultVersion,
		channels: make(map[uint32]string),
		vars:     make(map[string]ConVar),
		pongs:    make(map[string]chan struct{}),
		pictures: make(map[uint64]chan []byte),
	}
}

// awaitInfo waits for the game to describe itself, for at most limit.
func (c *Client) awaitInfo(ctx context.Context, limit time.Duration) error {
	//gostyle:timer deadline
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case <-c.ready:
		return nil
	case <-c.done:
		return c.Err()
	case <-timer.C:
		return ErrNoSlot
	case <-ctx.Done():
		return ctx.Err()
	}
}

// awaitReplay waits for the replayed log to end, or for no line to arrive for
// as long as quiet. wake receives after lines arrive.
func (c *Client) awaitReplay(ctx context.Context, wake <-chan struct{}, quiet time.Duration) error {
	//gostyle:timer deadline
	timer := time.NewTimer(quiet)
	defer timer.Stop()
	for {
		select {
		case <-c.replayed:
			return nil
		case <-wake:
			timer.Reset(quiet)
		case <-timer.C:
			c.mu.Lock()
			defer c.mu.Unlock()
			c.history.end()
			return nil
		case <-c.done:
			return c.Err()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Close ends the connection. The game keeps running.
func (c *Client) Close() error {
	c.end(errClosed)
	return nil
}

// Done returns a channel that closes when the connection ends.
func (c *Client) Done() <-chan struct{} { return c.done }

// Err returns why the connection ended, or nil while it is open.
func (c *Client) Err() error {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.err
}

// Log returns the game's newest log lines, which stay readable after the
// connection ends.
func (c *Client) Log() *Log { return &c.log }

// Info describes the game.
func (c *Client) Info() Info {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.info
}

// Address is the game's address.
func (c *Client) Address() string { return c.conn.RemoteAddr().String() }

// Map returns the map the game last said it runs, or empty.
func (c *Client) Map() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.mapName
}

// Channels returns the names of the game's log channels, in order.
func (c *Client) Channels() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Sorted(maps.Values(c.channels))
}

// Invalid returns how many packets did not parse and why the newest did not.
func (c *Client) Invalid() (int, string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.invalid, c.lastInvalid
}

// ConVar returns the variable or command called name, whatever its case, and
// whether the game listed it.
func (c *Client) ConVar(name string) (ConVar, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	found, ok := c.vars[key(name)]
	return found, ok
}

// ConVars returns every variable and command the game listed, by name.
func (c *Client) ConVars() []ConVar {
	// Copy the list, then sort it without holding up the connection.
	c.mu.RLock()
	vars := slices.Collect(maps.Values(c.vars))
	c.mu.RUnlock()
	slices.SortFunc(vars, func(a, b ConVar) int { return strings.Compare(key(a.Name), key(b.Name)) })
	return vars
}

// end records why the connection ended, closes it, and wakes every waiter.
// Only the first call counts.
func (c *Client) end(err error) {
	// Keep the first reason.
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return
	}

	// Close the connection.
	c.err = err
	close(c.done)
	_ = c.conn.Close()
}

// send sends one packet.
func (c *Client) send(packet Packet) error {
	// Take the connection while it is open.
	c.sending.Lock()
	defer c.sending.Unlock()
	if err := c.Err(); err != nil {
		return err
	}

	// Write the packet whole. When part of it may be sent, nothing can follow
	// it.
	_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
	if _, err := c.conn.Write(AppendPacket(nil, packet)); err != nil {
		c.end(errors.Wrap(err, "the console connection failed"))
		return c.Err()
	}
	return nil
}

// Ping returns how long the game takes to answer. It answers between frames,
// so a loading game is slow to.
func (c *Client) Ping(ctx context.Context) (time.Duration, error) {
	// Expect the answer, which carries the same bytes.
	data := binary.BigEndian.AppendUint64(nil, rand.Uint64())
	pong := make(chan struct{})
	c.mu.Lock()
	c.pongs[string(data)] = pong
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.pongs, string(data))
	}()

	// Ask, and wait.
	start := time.Now()
	if err := c.send(Packet{Tag: TagPing, Version: PingVersion, Payload: data}); err != nil {
		return 0, err
	}
	select {
	case <-pong:
		return time.Since(start), nil
	case <-c.done:
		return 0, c.Err()
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}
