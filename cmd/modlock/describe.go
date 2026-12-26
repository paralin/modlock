package main

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/plaintext"
	"github.com/paralin/modlock/internal/play"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/profile"
)

// stackFrames is how many calls of a slow frame's stack a line names.
const stackFrames = 4

// foreign returns text that may come from a player, a mod or another PC, safe
// to print. Each further line is indented, so none can pass for a line of the
// session's own.
func foreign(text string) string {
	return strings.ReplaceAll(plaintext.Text(text), "\n", "\n    ")
}

// describe returns the lines that tell a person about event, or none for one
// that only a program needs. It follows the players' names. Callers hold mu.
func (p *printer) describe(event *cli.Event) []line {
	switch body := event.GetBody().(type) {
	case *cli.Event_Built:
		// A session marks each good build. The tools' own output says what
		// failed.
		if p.headed && !p.brief && body.Built.GetOk() {
			return []line{{mark: report.Good, text: "built " + filepath.Base(body.Built.GetDir())}}
		}
	case *cli.Event_Sandbox:
		return []line{
			{mark: report.Stand, text: body.Sandbox.GetReason() + "; running the mods in the sandbox, without the game, with a stand-in player"},
			{label: "input", text: "type a command, such as /hello, and press Enter to send it as the player"},
			{label: "run", text: play.RunHint},
		}
	case *cli.Event_Linked:
		lines := []line{{flush: true, text: "linked to " + plaintext.Line(body.Linked.GetModName()) + " (" + plaintext.Line(body.Linked.GetSlug()) + ")"}}
		if repository := body.Linked.GetRepository(); repository != "" {
			lines = append(lines, line{flush: true, text: "source: " + plaintext.Line(repository)})
		}
		return lines
	case *cli.Event_Host:
		return describeHost(body.Host, p.name(body.Host))
	}
	return nil
}

// name follows each player's name through joins and leaves, and returns the
// name of the player who joined or left in event. Callers hold mu.
func (p *printer) name(event *control.HostEvent) string {
	switch body := event.GetBody().(type) {
	case *control.HostEvent_Joined:
		if p.names == nil {
			p.names = make(map[int32]string)
		}
		p.names[body.Joined.GetSlot()] = body.Joined.GetName()
		return body.Joined.GetName()
	case *control.HostEvent_Left:
		name := p.names[body.Left.GetSlot()]
		delete(p.names, body.Left.GetSlot())
		return name
	}
	return ""
}

// describeHost describes an event of the game that a person follows. name is
// the player who joined or left in it.
func describeHost(event *control.HostEvent, name string) []line {
	one := func(mark report.Mark, text string) []line { return []line{{mark: mark, text: text}} }
	switch body := event.GetBody().(type) {
	case *control.HostEvent_Ready:
		if body.Ready.GetMap() == "" {
			return one(report.Ready, "ready")
		}
		return one(report.Ready, "server ready on "+body.Ready.GetMap())
	case *control.HostEvent_Joined:
		return one(report.Arrive, plaintext.Line(name)+" joined")
	case *control.HostEvent_Left:
		if name != "" {
			return one(report.Leave, plaintext.Line(name)+" left")
		}
	case *control.HostEvent_Chat:
		return []line{{lead: plaintext.Line(body.Chat.GetName()) + ":", tone: bold, text: plaintext.Line(body.Chat.GetText())}}
	case *control.HostEvent_Started:
		if body.Started.GetReloaded() {
			return one(report.Reload, plaintext.Line(body.Started.GetMod())+" reloaded")
		}
		return one(report.Good, plaintext.Line(body.Started.GetMod())+" started")
	case *control.HostEvent_Log:
		return []line{{lead: "[" + plaintext.Line(body.Log.GetMod()) + "]", tone: dim, text: foreign(body.Log.GetText())}}
	case *control.HostEvent_Message:
		return []line{{lead: "[" + plaintext.Line(body.Message.GetMod()) + "]", tone: dim, text: foreign(describeMessage(body.Message))}}
	case *control.HostEvent_Failed:
		text := body.Failed.GetError()
		if mod := body.Failed.GetMod(); mod != "" {
			text = mod + ": " + text
		}
		return []line{{mark: report.Fail, text: foreign(text), failure: true}}
	case *control.HostEvent_Calls:
		if refused := describeRefused(body.Calls); refused != "" {
			return one(report.Warn, refused)
		}
	case *control.HostEvent_Called:
		return describeCalled(body.Called)
	case *control.HostEvent_SlowFrame:
		return describeSlowFrame(body.SlowFrame)
	case *control.HostEvent_CommandFailed:
		return one(report.Warn, plaintext.Line(body.CommandFailed.GetLine())+": "+body.CommandFailed.GetReason())
	}
	return nil
}

// describeMessage describes a message as the player sees it.
func describeMessage(message *control.PlayerMessage) string {
	switch message.GetKind() {
	case control.MessageKind_MESSAGE_KIND_CENTER:
		return "the player sees mid-screen: " + message.GetText()
	case control.MessageKind_MESSAGE_KIND_ANNOUNCEMENT:
		return "the player sees an announcement: " + message.GetTitle() + ": " + message.GetText()
	default:
		return "the player sees in chat: " + message.GetText()
	}
}

// describeCalled describes what a console line showed, or why it did not run.
// A mod whose language has no console serves no such service.
func describeCalled(result *control.ModCallResult) []line {
	// Say why it did not run.
	failure := result.GetError()
	if strings.Contains(failure, "serves no service") {
		return []line{{mark: report.Warn, text: result.GetMod() + " has no console; a mod written in Python has one"}}
	}
	if failure != "" {
		return []line{{mark: report.Fail, text: foreign(failure)}}
	}

	// Show each line it printed.
	var lines []line
	if shown := string(result.GetPayload()); shown != "" {
		for text := range strings.SplitSeq(strings.TrimRight(shown, "\n"), "\n") {
			lines = append(lines, line{text: text})
		}
	}
	return lines
}

// describeSlowFrame describes a report of a mod's slow frames: the slowest
// frame, and below it the call stacks most samples found, innermost call
// first. A frame that ended before the first sample has no stacks.
func describeSlowFrame(slow *control.ModSlowFrame) []line {
	// Describe the frame and its share of host work.
	frame := slow.GetReport()
	text := fmt.Sprintf("%s: a frame took %d ms", slow.GetMod(), (frame.GetTookMicros()+500)/1000)
	if host := frame.GetHostMicros(); host >= 1000 {
		text += fmt.Sprintf(", %d ms of it in host calls", (host+500)/1000)
	}
	if frame.GetSkipped() > 0 {
		text += fmt.Sprintf(", and the mod skipped %d of %d frames to repay slow ones", frame.GetSkipped(), frame.GetFrames())
	}

	// Name the stacks.
	lines := []line{{mark: report.Warn, text: text}}
	samples := frame.GetSamples()
	for _, stack := range samples.GetStacks() {
		found := fmt.Sprintf("  %d of %d samples in %s", stack.GetSamples(), samples.GetTotal(), describeStack(stack.GetFrames()))
		lines = append(lines, line{lead: found, tone: dim})
	}
	return lines
}

// describeStack names the first calls of a stack, innermost first, such as
// "update (src/main.ts:12) < tick (src/main.ts:30)", with each file under the
// working directory named from it.
func describeStack(frames []*profile.StackFrame) string {
	// Name each call from the working directory.
	wd, _ := os.Getwd()
	var parts []string
	for i, frame := range frames {
		if i == stackFrames {
			parts = append(parts, "...")
			break
		}
		file := frame.GetFile()
		if relative, err := filepath.Rel(wd, file); err == nil && filepath.IsAbs(file) && filepath.IsLocal(relative) {
			file = filepath.ToSlash(relative)
		}
		parts = append(parts, describeFrame(frame, file))
	}
	return strings.Join(parts, " < ")
}

// call is one call of a stack, as the game or the service reports it.
type call interface {
	// GetFunction returns the function's name, or empty.
	GetFunction() string
	// GetLine returns the 1-based line, or zero.
	GetLine() uint32
}

// describeFrame names one call in file, with its line when both are known.
func describeFrame(frame call, file string) string {
	name := cmp.Or(frame.GetFunction(), "<anonymous>")
	switch {
	case file == "":
		return name
	case frame.GetLine() > 0:
		return fmt.Sprintf("%s (%s:%d)", name, file, frame.GetLine())
	default:
		return name + " (" + file + ")"
	}
}

// describeRefused names the calls the host refused in one report of a mod's
// calls, or is empty when it refused none. A program reads the report in full.
func describeRefused(calls *control.ModCalls) string {
	// Name each refused call, and remember the methods they belong to.
	var refused []string
	keyed := make(map[string]bool)
	for _, key := range calls.GetProfile().GetKeys() {
		if n := key.GetCounts().GetRefused(); n > 0 {
			keyed[key.GetMethod()] = true
			refused = append(refused, fmt.Sprintf("%s %s ×%d", cmp.Or(key.GetMethod(), "unknown method"), key.GetKey(), n))
		}
	}

	// Name each other method with refused calls.
	for _, method := range calls.GetProfile().GetMethods() {
		if n := method.GetCounts().GetRefused(); n > 0 && !keyed[method.GetMethod()] {
			refused = append(refused, fmt.Sprintf("%s ×%d", method.GetMethod(), n))
		}
	}
	if len(refused) == 0 {
		return ""
	}
	return calls.GetMod() + ": the host refused " + strings.Join(refused, ", ")
}

// describePlaytest describes one event of a linked mod's playtests. Each
// further line of an error or a log is indented, so text from a player or a
// mod cannot pass for another event.
func describePlaytest(event *publish.PlaytestEvent) string {
	// Describe what happened. The Steam account comes before the name, which
	// its player chooses.
	var what string
	switch body := event.GetBody().(type) {
	case *publish.PlaytestEvent_Chat:
		what = fmt.Sprintf("chat from %d (%s): %s", body.Chat.GetSteamId(), body.Chat.GetName(), body.Chat.GetText())
	case *publish.PlaytestEvent_Load:
		what = describeLoad(body.Load)
	case *publish.PlaytestEvent_Problem:
		kind := "problem "
		if body.Problem.GetSlow() {
			kind = "slow problem "
		}
		what = kind + body.Problem.GetProblemId() + ": " + body.Problem.GetMessage()
	case *publish.PlaytestEvent_Presence:
		verb := "left"
		if body.Presence.GetJoined() {
			verb = "joined"
		}
		what = fmt.Sprintf("%d %s (%s)", body.Presence.GetSteamId(), verb, body.Presence.GetName())
	case *publish.PlaytestEvent_Lobby:
		verb := "closed"
		if body.Lobby.GetOpen() {
			verb = "opened"
		}
		what = "lobby " + verb + ": " + body.Lobby.GetGameName()
	case *publish.PlaytestEvent_Missed:
		what = "some events before this were lost"
	case *publish.PlaytestEvent_Log:
		what = "log:\n" + strings.Join(body.Log.GetLines(), "\n")
	}

	// Say when and where, as modlock logs does.
	head := time.UnixMilli(event.GetAtUnixMillis()).UTC().Format("15:04:05Z")
	if where := strings.TrimSpace(event.GetLobbyId() + " " + event.GetVersion()); where != "" {
		head += " [" + where + "]"
	}
	return head + " " + strings.ReplaceAll(what, "\n", "\n    ")
}

// describeLoad describes what became of a version in a running lobby.
func describeLoad(load *publish.PlaytestLoad) string {
	switch load.GetState() {
	case publish.PlaytestLoadState_PLAYTEST_LOAD_STATE_LOADED:
		return "the version loaded"
	case publish.PlaytestLoadState_PLAYTEST_LOAD_STATE_FAILED:
		return "the version did not load: " + load.GetError()
	case publish.PlaytestLoadState_PLAYTEST_LOAD_STATE_NEXT_GAME:
		return "the version plays from the next game, because it changes files the players' games have loaded"
	default:
		return "the version is in a state this modlock does not know; run modlock update"
	}
}
