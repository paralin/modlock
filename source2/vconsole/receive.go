package vconsole

import (
	"bufio"
	"encoding/binary"
	"io"
	"maps"
	"strconv"
	"strings"

	"github.com/pkg/errors"
)

// read handles packets until the connection ends. The game's own frames wait
// once 1024 packets queue for a client, so nothing here blocks on a reader.
func (c *Client) read() {
	reader := NewReader(bufio.NewReaderSize(c.conn, readBuffer))
	for {
		// Stop at the end of the connection.
		packet, err := reader.Next()
		if err == io.EOF {
			c.end(errors.New("the game closed the console connection"))
			return
		}
		if err != nil {
			c.end(errors.Wrap(err, "the console connection failed"))
			return
		}

		// The length still frames the next packet, so a bad payload costs only
		// itself.
		if err := c.handle(packet); err != nil {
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
		c.keepVars(vars...)
	case TagConVar:
		found, err := parseConVar(packet.Payload)
		if err != nil {
			return err
		}
		c.keepVars(found)
	case TagPong:
		c.handlePong(string(packet.Payload))
	case TagScreenshot:
		return c.handleScreenshot(packet.Payload)
	}
	return nil
}

// infoSize is the length of the part of a TagInfo payload this package reads:
// twelve bytes, then the executable and the content directory in 32 bytes each.
const infoSize = 76

// handleInfo takes in the game's description. The game drops a command whose
// version differs from the description's, without a word.
func (c *Client) handleInfo(packet Packet) error {
	// A description starts with whether the game has one.
	if len(packet.Payload) < infoSize {
		return errors.New("the game's description is truncated")
	}
	if binary.BigEndian.Uint32(packet.Payload) == 0 {
		return nil
	}

	// Keep it, and tell Dial of the first.
	c.mu.Lock()
	defer c.mu.Unlock()
	c.info = Info{Executable: text(packet.Payload[12:44]), GameDir: text(packet.Payload[44:infoSize])}
	c.version = packet.Version
	select {
	case <-c.ready:
	default:
		close(c.ready)
	}
	return nil
}

// keepVars takes in listed variables and commands.
func (c *Client) keepVars(vars ...ConVar) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, found := range vars {
		c.vars[key(found.Name)] = found
	}
}

// handlePong answers the ping that sent data.
func (c *Client) handlePong(data string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if pong, ok := c.pongs[data]; ok {
		delete(c.pongs, data)
		close(pong)
	}
}

// handlePrint keeps one log line.
func (c *Client) handlePrint(payload []byte) error {
	// Read the line.
	line, err := parsePrint(payload)
	if err != nil {
		return err
	}

	// Name its channel, by its ID when the game did not name it.
	c.mu.Lock()
	defer c.mu.Unlock()
	name, ok := c.channels[line.ChannelID]
	if !ok {
		name = strconv.FormatUint(uint64(line.ChannelID), 16)
	}
	line.Channel = name
	if quoted, ok := strings.CutPrefix(line.Text, `Map: "`); ok {
		c.mapName = strings.TrimPrefix(strings.TrimSuffix(quoted, `"`), "maps/")
	}

	// Keep it before Dial learns that the replay ended with it.
	replayed, last := c.history.add(line.Text)
	line.History = replayed
	c.log.add(line)
	if last {
		close(c.replayed)
	}
	return nil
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

// add takes in the log's next line, and reports whether the game replayed it
// and whether the replay ended with it.
func (h *history) add(text string) (replayed, last bool) {
	if h.over {
		return false, false
	}
	h.over = h.ends(text)
	return true, h.over
}

// end takes every later line as written during this connection.
func (h *history) end() { h.over = true }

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
