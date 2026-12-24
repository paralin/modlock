package vconsole_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image/png"
	"math"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/paralin/modlock/source2/vconsole"
	"github.com/paralin/modlock/source2/vconsole/vconsoletest"
)

// attach connects a session to game.
func attach(t *testing.T, game *vconsoletest.Game) *vconsole.Session {
	t.Helper()
	session, err := vconsole.Attach(t.Context(), game.Address())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// texts returns the text of each line.
func texts(lines []vconsole.Line) []string {
	found := make([]string, len(lines))
	for i, line := range lines {
		found[i] = line.Text
	}
	return found
}

// TestPacketFraming writes the header as the engine lays it out, reads packets
// that arrive a byte at a time, and stops at a length no packet can have.
func TestPacketFraming(t *testing.T) {
	// The length counts the header, and both numbers are big-endian.
	data := vconsole.AppendPacket(nil, vconsole.Packet{Tag: vconsole.TagCommand, Version: 212, Payload: []byte("hi\x00")})
	want := []byte("CMND\x00\xd4\x00\x00\x00\x0f\x00\x00hi\x00")
	if !bytes.Equal(data, want) {
		t.Fatalf("framed %q, want %q", data, want)
	}

	// Read two packets from a stream that splits them anywhere. A picture
	// stays valid after the next packet.
	data = vconsole.AppendPacket(nil, vconsole.Packet{Tag: vconsole.TagScreenshot, Version: 3, Payload: []byte("picture")})
	data = append(data, want...)
	reader := vconsole.NewReader(&trickle{data})
	picture, err := reader.Next()
	if err != nil {
		t.Fatal(err)
	}
	command, err := reader.Next()
	if err != nil {
		t.Fatal(err)
	}
	if string(picture.Payload) != "picture" || command.Tag != vconsole.TagCommand || command.Version != 212 || string(command.Payload) != "hi\x00" {
		t.Fatalf("read %v and %v", picture, command)
	}

	// Refuse a length shorter than the header or past the engine's limit.
	for _, length := range []uint32{11, vconsole.MaxPacket + 1} {
		header := bytes.Clone(want[:vconsole.HeaderSize])
		binary.BigEndian.PutUint32(header[6:], length)
		if _, err := vconsole.NewReader(bytes.NewReader(header)).Next(); err == nil || !strings.Contains(err.Error(), "impossible length") {
			t.Errorf("length %d: %v", length, err)
		}
	}
}

// trickle reads its data one byte at a time.
type trickle struct{ data []byte }

// Read returns the next byte.
func (r *trickle) Read(p []byte) (int, error) {
	n := copy(p[:1], r.data)
	r.data = r.data[n:]
	return n, nil
}

// TestReplayedLog tells the lines a game replays from new ones, though the
// replay holds an earlier console's connection line and output.
func TestReplayedLog(t *testing.T) {
	game := (&vconsoletest.Game{
		Vars: map[string]string{"engine_no_focus_sleep": "50", "fps_max": "240"},
		History: []string{
			"VConsole client connection from 10.0.0.1",
			"fps_max = 30",
			`Map: "maps/dl_midtown"`,
		},
	}).Listen(t)
	session := attach(t, game)
	client := session.Client()

	// The game's description, map and channels are known at once.
	if info := client.Info(); info.Executable != "deadlock" || info.GameDir != "citadel" {
		t.Errorf("info %+v", info)
	}
	if client.Map() != "dl_midtown" || !slices.Contains(client.Channels(), "Panorama") {
		t.Errorf("map %q, channels %v", client.Map(), client.Channels())
	}

	// The replay is history, and its values answer no query.
	if got := client.Log().Newest(10, vconsole.Filter{Contains: "fps_max"}); len(got) != 1 || !got[0].History {
		t.Errorf("replayed lines %+v", got)
	}
	if _, err := session.Set(t.Context(), vconsole.Set{Name: "fps_max", Value: "60"}); err != nil {
		t.Fatal(err)
	}
	if changed := session.Changed(); !slices.Contains(changed, vconsole.Set{Name: "fps_max", Value: "240"}) {
		t.Errorf("recorded %v, want fps_max 240", changed)
	}

	// New lines filter by channel, severity and sequence.
	after := client.Log().Last()
	game.Print("Panorama", vconsole.SeverityMessage, "loaded hud")
	game.Print("Panorama", vconsole.SeverityWarning, "no such panel")
	line, err := client.WaitForLine(t.Context(), vconsole.Filter{Channel: "panorama", After: after, MinSeverity: vconsole.SeverityWarning})
	if err != nil || line.Text != "no such panel" || line.History || line.Time != 1234 {
		t.Errorf("line %+v, %v", line, err)
	}
	if got := texts(client.Log().Newest(10, vconsole.Filter{Channel: "Panorama", NoHistory: true})); !slices.Equal(got, []string{"loaded hud", "no such panel"}) {
		t.Errorf("Panorama lines %q", got)
	}
}

// TestLogKeepsTheNewestLines drops the oldest lines past the log's capacity
// and keeps every reader's order.
func TestLogKeepsTheNewestLines(t *testing.T) {
	game := (&vconsoletest.Game{}).Listen(t)
	client := attach(t, game).Client()
	for i := range vconsole.LogCapacity + 10 {
		game.Print("Console", vconsole.SeverityMessage, fmt.Sprintf("line %d", i))
	}
	last := fmt.Sprintf("line %d", vconsole.LogCapacity+9)
	if _, err := client.WaitForLine(t.Context(), vconsole.Filter{Contains: last}); err != nil {
		t.Fatal(err)
	}
	lines := client.Log().Newest(2*vconsole.LogCapacity, vconsole.Filter{})
	if len(lines) != vconsole.LogCapacity || lines[0].Text != "line 10" || lines[len(lines)-1].Text != last {
		t.Fatalf("kept %d lines, from %q to %q", len(lines), lines[0].Text, lines[len(lines)-1].Text)
	}
	if got := client.Log().Newest(5, vconsole.Filter{After: lines[len(lines)-3].Sequence}); len(got) != 2 {
		t.Errorf("after a sequence: %q", texts(got))
	}
}

// TestExecute collects each command's own output between markers, whether or
// not the game has echo, and speaks an older build's version.
func TestExecute(t *testing.T) {
	for _, game := range []*vconsoletest.Game{{}, {NoEcho: true}, {Version: 211}} {
		t.Run(fmt.Sprintf("version %d, no echo %v", game.Version, game.NoEcho), func(t *testing.T) {
			client := attach(t, game.Listen(t)).Client()

			// Commands that run at once each get their own line.
			var wait sync.WaitGroup
			for i := range 8 {
				wait.Go(func() {
					name := fmt.Sprintf("missing%d", i)
					output, err := client.Execute(t.Context(), name, vconsole.Execution{})
					if err != nil || !output.Completed || !slices.Equal(texts(output.Lines), []string{"Unknown command: " + name}) {
						t.Errorf("%s: %+v, %v", name, output, err)
					}
				})
			}
			wait.Wait()

			// The markers stay out of the log readers see.
			if got := client.Log().Newest(5, vconsole.Filter{Contains: "vconsole_end"}); len(got) != 0 {
				t.Errorf("the log shows %q", texts(got))
			}
		})
	}
}

// TestExecuteCollectsLateOutput keeps collecting until the log goes quiet, and
// says when the timeout cut it off.
func TestExecuteCollectsLateOutput(t *testing.T) {
	// Print a line shortly after each command.
	game := (&vconsoletest.Game{}).Listen(t)
	client := attach(t, game).Client()
	late := time.AfterFunc(50*time.Millisecond, func() { game.Print("Console", vconsole.SeverityMessage, "late") })
	defer late.Stop()
	output, err := client.Execute(t.Context(), "getpos", vconsole.Execution{Quiet: 400 * time.Millisecond})
	if err != nil || !output.Completed || output.Cut || len(output.Lines) != 2 || output.Lines[1].Text != "late" {
		t.Fatalf("output %+v, %v", output, err)
	}

	// The timeout ends a wait for quiet.
	output, err = client.Execute(t.Context(), "getpos", vconsole.Execution{Quiet: time.Minute, Timeout: 100 * time.Millisecond})
	if err != nil || !output.Completed || !output.Cut {
		t.Fatalf("cut output %+v, %v", output, err)
	}

	// A command the console would drop is refused before it is sent.
	for _, refused := range []string{"+jump; +attack", strings.Repeat("a", 511), "a\x00b"} {
		if _, err := client.Execute(t.Context(), refused, vconsole.Execution{}); err == nil {
			t.Errorf("%.20q was sent", refused)
		}
	}
}

// TestRun records the variables console text changes, reads them back, and
// restores them in one batch that sets sv_cheats last.
func TestRun(t *testing.T) {
	// Change two variables and run a command the game does not have.
	game := (&vconsoletest.Game{Clamp: map[string]string{"r_drawpanorama": "true"}}).Listen(t)
	session := attach(t, game)
	result, err := session.Run(t.Context(), "sv_cheats 1; r_drawpanorama 0; nonsense; getpos", vconsole.Execution{})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Completed || !slices.Equal(result.Unknown, []string{"nonsense"}) || len(result.Lines) != 1 {
		t.Errorf("result %+v", result)
	}
	if !slices.Equal(result.Mismatches, []vconsole.Mismatch{{Name: "r_drawpanorama", Asked: "0", Value: "true"}}) {
		t.Errorf("mismatches %+v", result.Mismatches)
	}

	// Only the variables that hold a new value wait to be restored.
	want := []vconsole.Set{{Name: "engine_no_focus_sleep", Value: "50"}, {Name: "sv_cheats", Value: "false"}}
	if changed := session.Changed(); !slices.Equal(changed, want) {
		t.Fatalf("changed %v, want %v", changed, want)
	}
	restoration, err := session.Restore(t.Context())
	if err != nil || len(restoration.Left) != 0 || !slices.Equal(restoration.Restored, []string{"sv_cheats", "engine_no_focus_sleep"}) {
		t.Fatalf("restored %+v, %v", restoration, err)
	}
	if game.Var("sv_cheats") != "false" || game.Var("engine_no_focus_sleep") != "50" {
		t.Errorf("the game holds sv_cheats %s, engine_no_focus_sleep %s", game.Var("sv_cheats"), game.Var("engine_no_focus_sleep"))
	}
	if commands := game.Commands(); !slices.Contains(commands, `sv_cheats "false"; engine_no_focus_sleep "50"`) {
		t.Errorf("no single restoring command in %q", commands)
	}
}

// TestRestoreKeepsWhatItCannotRestore reports a variable that did not take its
// old value, and tries it again the next time.
func TestRestoreKeepsWhatItCannotRestore(t *testing.T) {
	game := (&vconsoletest.Game{Clamp: map[string]string{"sv_cheats": "true"}}).Listen(t)
	session := attach(t, game)
	if _, err := session.Run(t.Context(), "sv_cheats 1", vconsole.Execution{}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		restoration, err := session.Restore(t.Context())
		if err != nil || !slices.Equal(restoration.Left, []vconsole.Set{{Name: "sv_cheats", Value: "false"}}) {
			t.Fatalf("restored %+v, %v", restoration, err)
		}
	}
}

// TestGuard keeps a session on local servers and leaves quitting to Quit.
func TestGuard(t *testing.T) {
	for commands, allowed := range map[string]bool{
		"connect 127.0.0.1:27067":          true,
		"echo hi; connect localhost:27067": true,
		`connect "192.168.1.20:27067"`:     true,
		"connect 100.100.1.2":              true,
		"connect [::1]:27067":              true,
		"connect":                          true,
		"echo quit":                        true,
		`echo "a; quit"`:                   true,
		"connect 203.0.113.9:27015":        false,
		"connect example.com":              false,
		"connect 127.0.0.1.example.com":    false,
		"Quit":                             false,
		"echo hi;exit":                     false,
		"echo hi\n+quit":                   false,
	} {
		if err := vconsole.Guard(commands); (err == nil) != allowed {
			t.Errorf("Guard(%q) = %v", commands, err)
		}
	}
}

// TestCamera moves the eye, reads back the third-person camera, and first
// removes the hideout's intro, once.
func TestCamera(t *testing.T) {
	game := (&vconsoletest.Game{Intro: true, History: []string{`Map: "dl_hideout"`}}).Listen(t)
	session := attach(t, game)
	for range 2 {
		camera, err := session.SetCamera(t.Context(), &vconsole.Vector{100, 200, 300}, &vconsole.Vector{10, 90, 0})
		if err != nil {
			t.Fatal(err)
		}
		if camera.Position != (vconsole.Vector{20, 200, 326}) || camera.Angles != (vconsole.Vector{10, 90, 0}) {
			t.Errorf("camera %+v", camera)
		}
	}
	commands := game.Commands()
	removed := slices.DeleteFunc(slices.Clone(commands), func(text string) bool { return !strings.Contains(text, "modifier_remove") })
	if len(removed) != 1 || !slices.Contains(commands, "setpos 100 200 236; setang 10 90 0") {
		t.Errorf("sent %q", commands)
	}
	if _, err := session.SetCamera(t.Context(), &vconsole.Vector{0, 0, math.Inf(1)}, nil); err == nil {
		t.Error("an infinite position was sent")
	}
}

// TestScreenshot passes the game's JPEG through untouched and encodes a PNG
// only for a .png.
func TestScreenshot(t *testing.T) {
	// Let two frames pass, then take the picture.
	game := (&vconsoletest.Game{}).Listen(t)
	shot, err := attach(t, game).Screenshot(t.Context(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if shot.Width != 32 || shot.Height != 18 {
		t.Errorf("size %dx%d", shot.Width, shot.Height)
	}

	// Save both forms.
	dir := filepath.Join(t.TempDir(), "shots")
	for _, name := range []string{"shot.jpg", "shot.png"} {
		if err := shot.Save(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if saved, err := os.ReadFile(filepath.Join(dir, "shot.jpg")); err != nil || !bytes.Equal(saved, shot.JPEG) {
		t.Errorf("the saved JPEG differs from the game's: %v", err)
	}
	saved, err := os.ReadFile(filepath.Join(dir, "shot.png"))
	if err != nil {
		t.Fatal(err)
	}
	if config, err := png.DecodeConfig(bytes.NewReader(saved)); err != nil || config.Width != 32 {
		t.Errorf("png %+v, %v", config, err)
	}
	if err := shot.Save(filepath.Join(dir, "shot.txt")); err == nil {
		t.Error("a picture was saved as .txt")
	}
}

// TestConVars reads the full list, merges a changed entry, and skips a packet
// it cannot read without losing the connection.
func TestConVars(t *testing.T) {
	game := (&vconsoletest.Game{}).Listen(t)
	session := attach(t, game)
	client := session.Client()
	cheats, ok := client.ConVar("SV_CHEATS")
	if !ok || cheats.Value != "false" || cheats.Command || !cheats.Hidden() || cheats.Help != "Help for sv_cheats" || !slices.Equal(cheats.Enum, []string{"OFF"}) {
		t.Errorf("sv_cheats %+v", cheats)
	}
	if noclip, ok := client.ConVar("noclip"); !ok || !noclip.Command {
		t.Errorf("noclip %+v", noclip)
	}

	// A change arrives as a list of one, and an older build's as its own kind.
	game.Send(vconsole.TagConVars, 2, []byte("not KeyValues3"))
	legacy := make([]byte, 81)
	copy(legacy, "r_scale")
	binary.BigEndian.PutUint32(legacy[76:], 0x3f800000)
	game.Send(vconsole.TagConVar, 212, legacy)
	if _, err := session.Set(t.Context(), vconsole.Set{Name: "sv_cheats", Value: "true"}); err != nil {
		t.Fatal(err)
	}
	if cheats, _ := client.ConVar("sv_cheats"); cheats.Value != "true" {
		t.Errorf("sv_cheats is %q after a change", cheats.Value)
	}
	if scale, ok := client.ConVar("r_scale"); !ok || scale.Max != "1" || scale.Min != "0" || scale.Valued {
		t.Errorf("r_scale %+v", scale)
	}
	if count, reason := client.Invalid(); count != 1 || !strings.HasPrefix(reason, "CVRB: ") {
		t.Errorf("invalid packets: %d, %q", count, reason)
	}
}

// TestConnection answers a ping, explains a game with no free slot, and ends
// every wait when the game exits.
func TestConnection(t *testing.T) {
	// Ping a game, then end it under a waiting reader.
	game := (&vconsoletest.Game{}).Listen(t)
	client := attach(t, game).Client()
	if _, err := client.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
	failed := make(chan error, 1)
	go func() {
		_, err := client.WaitForLine(context.Background(), vconsole.Filter{Contains: "never"})
		failed <- err
	}()
	game.Exit()
	if err := <-failed; err == nil {
		t.Error("the wait outlived the game")
	}
	<-client.Done()
	if _, err := client.Execute(t.Context(), "getpos", vconsole.Execution{}); err == nil {
		t.Error("a command ran in a game that exited")
	}

	// Give up on a game that says nothing.
	silent := (&vconsoletest.Game{Silent: true}).Listen(t)
	if _, err := vconsole.DialWithin(t.Context(), silent.Address(), 50*time.Millisecond, time.Second); !errors.Is(err, vconsole.ErrNoSlot) {
		t.Errorf("a silent game: %v", err)
	}
}

// starter starts a stand-in game on the port its options name.
type starter struct {
	t       *testing.T
	game    *vconsoletest.Game
	options []string
}

// LaunchDeadlock starts the game a moment later, as Steam does.
func (s *starter) LaunchDeadlock(_ context.Context, options ...string) error {
	s.options = options
	port := options[slices.Index(options, "-vconport")+1]
	time.AfterFunc(100*time.Millisecond, func() {
		listener, err := net.Listen("tcp", "127.0.0.1:"+port)
		if err != nil {
			s.t.Error(err)
			return
		}
		s.game.Serve(s.t, listener)
	})
	return nil
}

// TestStart starts an insecure game on a free port, waits for its console, and
// restores its settings before it quits.
func TestStart(t *testing.T) {
	launched := &starter{t: t, game: &vconsoletest.Game{}}
	session, err := vconsole.Start(t.Context(), vconsole.Launch{Starter: launched, Options: []string{"-sw"}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(launched.options, "-insecure") || !slices.Contains(launched.options, "-sw") {
		t.Errorf("options %q", launched.options)
	}
	if launched.game.Var("engine_no_focus_sleep") != "0" {
		t.Error("the game sleeps behind other windows")
	}
	if _, err := session.Quit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if commands := launched.game.Commands(); commands[len(commands)-1] != "quit" || launched.game.Var("engine_no_focus_sleep") != "50" {
		t.Errorf("quit after %q with engine_no_focus_sleep %s", commands, launched.game.Var("engine_no_focus_sleep"))
	}
}
