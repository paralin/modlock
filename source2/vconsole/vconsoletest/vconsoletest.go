// Package vconsoletest stands in for a game's console in tests: it speaks the
// server side of VConsole2 and answers the commands Modlock sends.
package vconsoletest

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/paralin/modlock/source2/kv3"
	"github.com/paralin/modlock/source2/vconsole"
)

// Game is a stand-in game that listens for a console. Set its fields before
// Listen.
type Game struct {
	// Version is the protocol version of the build. It drops a command that
	// carries another, as the engine does.
	Version uint16
	// History are the lines replayed to a new client.
	History []string
	// Vars are the console variables by name.
	Vars map[string]string
	// Silent accepts connections and says nothing, as a game with no slot.
	Silent bool
	// NoEcho leaves out the echo command.
	NoEcho bool
	// Intro gives the player the hideout's intro.
	Intro bool
	// Clamp bounds what a variable takes, by name.
	Clamp map[string]string

	// listener accepts the console.
	listener net.Listener
	// mu guards the fields below, and keeps packets whole.
	mu sync.Mutex
	// conn is the connected console.
	conn net.Conn
	// commands are the texts of the commands received.
	commands []string
	// position and angles are the player's.
	position, angles [3]float64
	// accepted counts connections.
	accepted int
}

// channels are the log channels the game names.
var channels = []string{"Console", "Panorama", "VConComm"}

// Listen starts the game on a free loopback port until the test ends.
func (g *Game) Listen(t testing.TB) *Game {
	// Serve a port of this computer alone.
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g.Serve(t, listener)
	return g
}

// Serve runs the game on listener until the test ends.
func (g *Game) Serve(t testing.TB, listener net.Listener) {
	// Describe a current build with a few variables, unless the test chose.
	if g.Version == 0 {
		g.Version = vconsole.DefaultVersion
	}
	if g.Vars == nil {
		g.Vars = map[string]string{"engine_no_focus_sleep": "50", "sv_cheats": "false", "r_drawpanorama": "true"}
	}

	// Serve one console at a time.
	g.listener = listener
	served := make(chan struct{})
	go func() {
		defer close(served)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			g.serve(conn)
		}
	}()

	// Close both ends with the test.
	t.Cleanup(func() {
		_ = listener.Close()
		g.Exit()
		<-served
	})
}

// Address is the game's address.
func (g *Game) Address() string { return g.listener.Addr().String() }

// Exit closes the console's connection, as a game that exits does.
func (g *Game) Exit() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.conn != nil {
		_ = g.conn.Close()
	}
}

// Commands returns the texts of the commands received, without the markers
// that delimit output.
func (g *Game) Commands() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(g.commands), func(text string) bool {
		return strings.Contains(text, "__vconsole_end_")
	})
}

// Accepted returns how many connections the game took.
func (g *Game) Accepted() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.accepted
}

// Var returns a variable's value.
func (g *Game) Var(name string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.Vars[name]
}

// Print logs text on channel.
func (g *Game) Print(channel string, severity vconsole.Severity, text string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.print(channel, severity, text)
}

// Send sends one packet.
func (g *Game) Send(tag vconsole.Tag, version uint16, payload []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.send(tag, version, payload)
}

// serve runs one console's connection.
func (g *Game) serve(conn net.Conn) {
	// Greet the console.
	defer conn.Close()
	g.mu.Lock()
	g.conn = conn
	g.accepted++
	if !g.Silent {
		g.greet()
	}
	g.mu.Unlock()

	// Answer its packets.
	reader := vconsole.NewReader(bufio.NewReader(conn))
	for {
		packet, err := reader.Next()
		if err != nil {
			return
		}
		g.mu.Lock()
		quit := !g.Silent && g.answer(packet)
		g.mu.Unlock()
		if quit {
			return
		}
	}
}

// greet sends the packets every new console gets, in the engine's order.
func (g *Game) greet() {
	// Describe the game.
	info := make([]byte, 85)
	binary.BigEndian.PutUint32(info, 1)
	copy(info[12:], "deadlock\x00garbage")
	copy(info[44:], "citadel")
	g.send(vconsole.TagInfo, g.Version, info)

	// List the channels.
	list := binary.BigEndian.AppendUint16(nil, uint16(len(channels)))
	for _, name := range channels {
		entry := make([]byte, 58)
		binary.BigEndian.PutUint32(entry, vconsole.ChannelID(name))
		copy(entry[24:], name)
		list = append(list, entry...)
	}
	g.send(vconsole.TagChannels, g.Version, list)
	g.print("VConComm", vconsole.SeverityMessage, "Connection in progress...")

	// List the variables and the commands.
	names := slices.Sorted(maps.Keys(g.Vars))
	entries := make([]any, 0, len(names)+len(commandNames))
	for _, name := range names {
		entries = append(entries, g.entry(name))
	}
	for _, name := range commandNames {
		entries = append(entries, map[string]any{"m_szName": name, "m_nFlags": uint64(0), "m_bCommand": true})
	}
	g.list(entries)

	// Replay the log between its banners.
	if len(g.History) != 0 {
		g.banner("=============== VConsole Buffered Messages ===============")
		for _, text := range g.History {
			g.print("Console", vconsole.SeverityMessage, text)
		}
		g.banner("=============== End VConsole Buffered Messages ===============")
	}
	g.print("VConComm", vconsole.SeverityMessage, "VConsole client connection from 127.0.0.1")
}

// commandNames are the commands the game lists.
var commandNames = []string{"connect", "echo", "getpos", "noclip", "quit", "setang", "setpos"}

// banner prints the three lines around text.
func (g *Game) banner(text string) {
	rule := strings.Repeat("=", len(text))
	for _, line := range []string{rule, text, rule} {
		g.print("VConComm", vconsole.SeverityMessage, line)
	}
}

// entry describes a variable as the game lists it.
func (g *Game) entry(name string) map[string]any {
	return map[string]any{
		"m_szName": name, "m_nFlags": uint64(vconsole.FlagDefensive), "m_nType": int32(9), "m_szValue": g.Vars[name],
		"m_szDefault": "0", "m_szHelpString": "Help for " + name, "m_bCommand": false,
		"m_vecEnum": []any{map[string]any{"m_szName": "OFF"}},
	}
}

// list sends listed entries.
func (g *Game) list(entries []any) {
	data, err := kv3.Encode(map[string]any{"m_vecDetails": entries})
	if err != nil {
		panic(err)
	}
	g.send(vconsole.TagConVars, 2, data)
}

// print sends one log line.
func (g *Game) print(channel string, severity vconsole.Severity, text string) {
	// Name the channel, the severity and a time.
	payload := make([]byte, 28)
	binary.BigEndian.PutUint32(payload, vconsole.ChannelID(channel))
	binary.BigEndian.PutUint32(payload[8:], uint32(severity))
	binary.BigEndian.PutUint32(payload[16:], 1234)

	// The text ends in a zero byte.
	g.send(vconsole.TagPrint, g.Version, append(payload, text+"\n\x00"...))
}

// send sends one packet to the connected console.
func (g *Game) send(tag vconsole.Tag, version uint16, payload []byte) {
	if g.conn != nil {
		_, _ = g.conn.Write(vconsole.AppendPacket(nil, vconsole.Packet{Tag: tag, Version: version, Payload: payload}))
	}
}

// answer handles one packet and reports whether the game quits.
func (g *Game) answer(packet vconsole.Packet) bool {
	switch packet.Tag {
	case vconsole.TagPing:
		g.send(vconsole.TagPong, packet.Version, packet.Payload)
	case vconsole.TagScreenshot:
		g.sendPicture(packet.Payload)
	case vconsole.TagCommand:
		if packet.Version != g.Version {
			return false
		}
		commands := strings.TrimSuffix(string(packet.Payload), "\x00")
		g.commands = append(g.commands, commands)
		for command := range strings.SplitSeq(commands, ";") {
			if g.run(strings.Fields(command)) {
				return true
			}
		}
	}
	return false
}

// sendPicture answers a request for a screenshot with a picture behind the
// request's ID and garbage.
func (g *Game) sendPicture(id []byte) {
	// Draw a white picture with one black corner.
	picture := image.NewRGBA(image.Rect(0, 0, 32, 18))
	for i := range picture.Pix {
		picture.Pix[i] = 0xff
	}
	picture.Set(0, 0, color.Black)

	// Send it as the game does.
	data := bytes.NewBuffer(append(bytes.Clone(id), 0xde, 0xad, 0xbe, 0xef))
	if err := jpeg.Encode(data, picture, nil); err != nil {
		panic(err)
	}
	g.send(vconsole.TagScreenshot, vconsole.ScreenshotVersion, data.Bytes())
}

// run runs one command and reports whether it quits.
func (g *Game) run(words []string) bool {
	// Split the command into its name and its argument.
	if len(words) == 0 {
		return false
	}
	say := func(text string) { g.print("Console", vconsole.SeverityMessage, text) }
	name, rest := words[0], strings.Trim(strings.Join(words[1:], " "), `"`)
	value, isVar := g.Vars[name]

	// Run it. A variable's bare name prints its value.
	switch {
	case name == "echo" && !g.NoEcho:
		say(rest)
	case name == "quit":
		return true
	case name == "getpos":
		say(fmt.Sprintf("setpos %f %f %f;setang %f %f %f",
			g.position[0]-80, g.position[1], g.position[2]+90, g.angles[0], g.angles[1], g.angles[2]))
	case name == "setpos":
		_, _ = fmt.Sscan(rest, &g.position[0], &g.position[1], &g.position[2])
	case name == "setang":
		_, _ = fmt.Sscan(rest, &g.angles[0], &g.angles[1], &g.angles[2])
	case name == "modifier_dump" && g.Intro:
		say("  modifier_citadel_hideout_intro")
	case name == "modifier_dump":
		say("  no modifiers")
	case name == "modifier_remove":
		g.Intro = false
	case name == "connect":
		say("Connecting to " + rest)
	case isVar && rest == "":
		say(name + " = " + value)
	case isVar:
		if limit, ok := g.Clamp[name]; ok {
			rest = limit
		}
		g.Vars[name] = rest
		g.list([]any{g.entry(name)})
	default:
		say("Unknown command: " + name)
	}
	return false
}
