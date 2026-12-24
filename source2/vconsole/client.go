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
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"maps"
	"math/rand/v2"
	"net"
	"slices"
	"strconv"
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
	// replayed is closed once the lines the game replayed have ended.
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
	client := &Client{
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
	wake, unwatch := client.log.watch()
	defer unwatch()
	go client.read()

	// Wait for the game to describe itself.
	fail := func(err error) (*Client, error) {
		client.end(err)
		return nil, err
	}
	//gostyle:timer deadline
	timer := time.NewTimer(first)
	defer timer.Stop()
	select {
	case <-client.ready:
	case <-client.done:
		return nil, client.Err()
	case <-timer.C:
		return fail(ErrNoSlot)
	case <-ctx.Done():
		return fail(ctx.Err())
	}

	// Wait for the replayed log to end, so no command mistakes an old line for
	// its output.
	timer.Reset(quiet)
	for {
		select {
		case <-client.replayed:
			return client, nil
		case <-wake:
			timer.Reset(quiet)
		case <-timer.C:
			client.mu.Lock()
			client.endHistory()
			client.mu.Unlock()
			return client, nil
		case <-client.done:
			return nil, client.Err()
		case <-ctx.Done():
			return fail(ctx.Err())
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
	c.mu.RLock()
	vars := slices.Collect(maps.Values(c.vars))
	c.mu.RUnlock()
	slices.SortFunc(vars, func(a, b ConVar) int { return strings.Compare(key(a.Name), key(b.Name)) })
	return vars
}

// end records why the connection ended, closes it, and wakes every waiter.
// Only the first call counts.
func (c *Client) end(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return
	}
	c.err = err
	close(c.done)
	_ = c.conn.Close()
}

// read handles packets until the connection ends. The game's own frames wait
// once 1024 packets queue for a client, so nothing here blocks on a reader.
func (c *Client) read() {
	reader := NewReader(bufio.NewReaderSize(c.conn, readBuffer))
	for {
		packet, err := reader.Next()
		if err == io.EOF {
			c.end(errors.New("the game closed the console connection"))
			return
		}
		if err != nil {
			c.end(errors.Wrap(err, "the console connection failed"))
			return
		}
		if err := c.handle(packet); err != nil {
			// The length still frames the next packet, so a bad payload costs
			// only itself.
			c.mu.Lock()
			c.invalid++
			c.lastInvalid = packet.Tag.String() + ": " + err.Error()
			c.mu.Unlock()
		}
	}
}

// handle takes in one packet. Kinds a console does not use are skipped.
func (c *Client) handle(packet Packet) error {
	switch packet.Tag {
	case TagInfo:
		return c.handleInfo(packet)
	case TagPrint:
		return c.handlePrint(packet.Payload)
	case TagChannels:
		names, err := parseChannels(packet.Payload)
		if err != nil {
			return err
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		maps.Copy(c.channels, names)
	case TagConVars:
		vars, err := parseConVars(packet.Payload)
		if err != nil {
			return err
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, found := range vars {
			c.vars[key(found.Name)] = found
		}
	case TagConVar:
		found, err := parseConVar(packet.Payload)
		if err != nil {
			return err
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.vars[key(found.Name)] = found
	case TagPong:
		c.mu.Lock()
		defer c.mu.Unlock()
		if pong, ok := c.pongs[string(packet.Payload)]; ok {
			delete(c.pongs, string(packet.Payload))
			close(pong)
		}
	case TagScreenshot:
		return c.handleScreenshot(packet.Payload)
	}
	return nil
}

// handleInfo takes in the game's description. The game drops a command whose
// version differs from the description's, without a word.
func (c *Client) handleInfo(packet Packet) error {
	if len(packet.Payload) < 76 {
		return errors.New("the game's description is truncated")
	}
	if binary.BigEndian.Uint32(packet.Payload) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.info = Info{Executable: text(packet.Payload[12:44]), GameDir: text(packet.Payload[44:76])}
	c.version = packet.Version
	select {
	case <-c.ready:
	default:
		close(c.ready)
	}
	return nil
}

// handlePrint keeps one log line.
func (c *Client) handlePrint(payload []byte) error {
	line, err := parsePrint(payload)
	if err != nil {
		return err
	}

	// Name its channel, and place it before or after the end of the replay.
	c.mu.Lock()
	defer c.mu.Unlock()
	name, ok := c.channels[line.ChannelID]
	if !ok {
		name = strconv.FormatUint(uint64(line.ChannelID), 16)
	}
	line.Channel = name
	line.History = !c.history.over
	if quoted, ok := strings.CutPrefix(line.Text, `Map: "`); ok {
		c.mapName = strings.TrimPrefix(strings.TrimSuffix(quoted, `"`), "maps/")
	}
	c.log.add(line)
	if !c.history.over && c.history.ends(line.Text) {
		c.endHistory()
	}
	return nil
}

// endHistory takes every later line as written during this connection.
// Callers hold mu.
func (c *Client) endHistory() {
	if !c.history.over {
		c.history.over = true
		close(c.replayed)
	}
}

// The banners around the replayed log, and the line that follows it.
const (
	historyStart   = "=============== VConsole Buffered Messages ==============="
	historyEnd     = "=============== End VConsole Buffered Messages ==============="
	connectionLine = "VConsole client connection from "
)

// history finds the end of the log the game replays to a new client. The
// replay runs between two banners of three lines each. A game with nothing to
// replay sends no banner, only the line that announces the connection, which
// the replay also holds for each earlier client.
type history struct {
	// started and ending are set once the middle line of each banner came.
	started, ending bool
	// over is set once the replay ended.
	over bool
}

// ends reports whether text is the replay's last line.
func (h *history) ends(text string) bool {
	switch {
	case text == historyStart:
		h.started = true
	case text == historyEnd:
		h.ending = true
	case !h.started:
		return strings.HasPrefix(text, connectionLine)
	case h.ending:
		return text != "" && strings.Trim(text, "=") == ""
	}
	return false
}

// send sends one packet.
func (c *Client) send(packet Packet) error {
	c.sending.Lock()
	defer c.sending.Unlock()
	if err := c.Err(); err != nil {
		return err
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
	if _, err := c.conn.Write(AppendPacket(nil, packet)); err != nil {
		// Part of the packet may be sent, so nothing can follow it.
		c.end(errors.Wrap(err, "the console connection failed"))
		return c.Err()
	}
	return nil
}

// SendCommand runs console text without waiting for its output.
func (c *Client) SendCommand(commands string) error {
	if err := checkCommands(commands); err != nil {
		return err
	}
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
	select {
	case c.turn <- struct{}{}:
		defer func() { <-c.turn }()
	case <-c.done:
		return nil, c.Err()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	// Send the text, then the marker apart from it, so an open quote in the
	// text cannot swallow the marker.
	wake, unwatch := c.log.watch()
	defer unwatch()
	seen := c.log.Last()
	c.mu.RLock()
	noEcho := c.noEcho
	c.mu.RUnlock()
	marker := markerPrefix + strconv.FormatUint(rand.Uint64(), 36) + "__"
	command := "echo " + marker
	if noEcho {
		command = marker
	}
	if strings.TrimSpace(commands) != "" {
		if err := c.SendCommand(commands); err != nil {
			return nil, err
		}
	}
	if err := c.SendCommand(command); err != nil {
		return nil, err
	}

	// Collect lines until the marker, then until the log goes quiet.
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
		lines := c.log.after(seen)
		for _, line := range lines {
			seen = line.Sequence
			if output.Completed || !c.endsOutput(line, marker, noEcho) {
				output.Lines = append(output.Lines, line)
				continue
			}
			output.Completed = true
			if how.Quiet <= 0 {
				return output, nil
			}
		}
		if output.Completed && len(lines) != 0 {
			quiet = time.After(how.Quiet)
		}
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

// endsOutput reports whether line is the marker's. In a game without echo, the
// complaint about echo stands in for the first marker, and the complaint about
// the marker itself for later ones.
func (c *Client) endsOutput(line Line, marker string, noEcho bool) bool {
	unknown, complaint := unknownCommand(line.Text)
	switch {
	case noEcho:
		return complaint && unknown == marker
	case complaint && unknown == "echo":
		c.mu.Lock()
		defer c.mu.Unlock()
		c.noEcho = true
		return true
	default:
		return line.ChannelID == consoleChannel && line.Text == marker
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

// screenshotData is where a TagScreenshot payload's JPEG starts, after the
// request's ID and four bytes of garbage.
const screenshotData = 12

// RequestScreenshot returns the last frame the game drew, with its interface,
// as the JPEG the game sent. A covered or minimized window draws no frames, so
// its picture is old.
func (c *Client) RequestScreenshot(ctx context.Context) ([]byte, error) {
	// Expect the picture under an ID. The game's own requests use zero.
	id := rand.Uint64() | 1
	picture := make(chan []byte, 1)
	c.mu.Lock()
	c.pictures[id] = picture
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.pictures, id)
	}()

	// Ask, and wait.
	payload := binary.LittleEndian.AppendUint64(nil, id)
	if err := c.send(Packet{Tag: TagScreenshot, Version: ScreenshotVersion, Payload: payload}); err != nil {
		return nil, err
	}
	select {
	case jpeg := <-picture:
		return jpeg, nil
	case <-c.done:
		return nil, c.Err()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// jpegStart is the first bytes of every JPEG.
var jpegStart = []byte{0xff, 0xd8, 0xff}

// handleScreenshot passes a picture to the request it answers. One nobody
// waits for any more is dropped.
func (c *Client) handleScreenshot(payload []byte) error {
	if len(payload) < screenshotData || !bytes.HasPrefix(payload[screenshotData:], jpegStart) {
		return errors.New("the screenshot holds no JPEG")
	}
	id := binary.LittleEndian.Uint64(payload)
	c.mu.Lock()
	defer c.mu.Unlock()
	if picture, ok := c.pictures[id]; ok {
		delete(c.pictures, id)
		picture <- payload[screenshotData:]
	}
	return nil
}
