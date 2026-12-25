package output

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/terminal/plaintext"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/profile"
)

// Host reports one event from the server.
func (p *Printer) Host(event *control.HostEvent) {
	// Note the mod that takes console lines, then send every event, interface
	// changes included, to a program.
	if started := event.GetStarted(); started != nil {
		p.mu.Lock()
		p.mod = started.GetMod()
		p.mu.Unlock()
	}
	if p.report(&cli.Event{Body: &cli.Event_Host{Host: event}}) {
		return
	}

	// Describe the events a person follows.
	switch name := p.name(event); {
	case event.GetReady() != nil && event.GetReady().GetMap() == "":
		p.Mark(Live, "ready")
	case event.GetReady() != nil:
		p.Mark(Live, "server ready on "+event.GetReady().GetMap())
	case event.GetJoined() != nil:
		p.Mark(Joined, name+" joined")
	case event.GetLeft() != nil && name != "":
		p.Mark(Left, name+" left")
	case event.GetChat() != nil:
		p.Line(p.pad() + paint(p.color, bold, plaintext.Line(event.GetChat().GetName())+":") + " " + plaintext.Line(event.GetChat().GetText()))
	case event.GetStarted() != nil && event.GetStarted().GetReloaded():
		p.Mark(Reloaded, event.GetStarted().GetMod()+" reloaded")
	case event.GetStarted() != nil:
		p.Mark(Done, event.GetStarted().GetMod()+" started")
	case event.GetLog() != nil:
		p.Line(p.pad() + paint(p.color, dim, "["+plaintext.Line(event.GetLog().GetMod())+"]") + " " + foreign(event.GetLog().GetText()))
	case event.GetMessage() != nil:
		p.Line(p.pad() + paint(p.color, dim, "["+plaintext.Line(event.GetMessage().GetMod())+"]") + " " + foreign(shown(event.GetMessage())))
	case event.GetFailed() != nil:
		p.failed(event.GetFailed().GetMod(), event.GetFailed().GetError())
	case event.GetCalls() != nil:
		p.refused(event.GetCalls())
	case event.GetCalled() != nil:
		p.called(event.GetCalled())
	case event.GetSlowFrame() != nil:
		p.slowFrame(event.GetSlowFrame())
	case event.GetCommandFailed() != nil:
		p.Mark(Warning, plaintext.Line(event.GetCommandFailed().GetLine())+": "+event.GetCommandFailed().GetReason())
	}
}

// RunHint tells a person how to reach a mod's console.
const RunHint = "start a line with > to run it in a Python mod, such as > modlock.players()"

// Started returns the mod that started or reloaded last, or empty before
// the first one.
func (p *Printer) Started() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mod
}

// called prints what a console line showed, or why it did not run. A mod
// whose language has no console serves no such service.
func (p *Printer) called(result *control.ModCallResult) {
	switch failure := result.GetError(); {
	case strings.Contains(failure, "serves no service"):
		p.Mark(Warning, result.GetMod()+" has no console; a mod written in Python has one")
	case failure != "":
		p.Mark(Failure, failure)
	case len(result.GetPayload()) != 0:
		for _, line := range strings.Split(strings.TrimRight(string(result.GetPayload()), "\n"), "\n") {
			p.Line(p.pad() + plaintext.Text(line))
		}
	}
}

// slowFrame prints one report of a mod's slow frames: the slowest frame, and
// below it the call stacks most samples found, innermost call first. A frame
// that ended before the first sample has no stacks.
func (p *Printer) slowFrame(slow *control.ModSlowFrame) {
	// Describe the frame and its share of host work.
	report := slow.GetReport()
	text := fmt.Sprintf("%s: a frame took %d ms", slow.GetMod(), (report.GetTookMicros()+500)/1000)
	if host := report.GetHostMicros(); host >= 1000 {
		text += fmt.Sprintf(", %d ms of it in host calls", (host+500)/1000)
	}
	if report.GetSkipped() > 0 {
		text += fmt.Sprintf(", and the mod skipped %d of %d frames to repay slow ones", report.GetSkipped(), report.GetFrames())
	}
	p.Mark(Warning, text)
	samples := report.GetSamples()
	for _, stack := range samples.GetStacks() {
		line := fmt.Sprintf("%d of %d samples in %s", stack.GetSamples(), samples.GetTotal(), describeFrames(stack.GetFrames(), 4))
		p.Line(p.pad() + "  " + paint(p.color, dim, plaintext.Line(line)))
	}
}

// describeFrames names the first limit frames of a stack, innermost first,
// such as "update (src/main.ts:12) < tick (src/main.ts:30)", with each file
// under the working directory named from it.
func describeFrames(frames []*profile.StackFrame, limit int) string {
	wd, _ := os.Getwd()
	var parts []string
	for i, frame := range frames {
		if i == limit {
			parts = append(parts, "...")
			break
		}
		file := frame.GetFile()
		if rel, err := filepath.Rel(wd, file); err == nil && filepath.IsAbs(file) && filepath.IsLocal(rel) {
			file = filepath.ToSlash(rel)
		}
		parts = append(parts, FrameName(frame.GetFunction(), file, frame.GetLine()))
	}
	return strings.Join(parts, " < ")
}

// FrameName names one frame of a stack, such as "update (src/main.ts:12)".
func FrameName(function, file string, line uint32) string {
	name := cmp.Or(function, "<anonymous>")
	switch {
	case file == "":
		return name
	case line == 0:
		return name + " (" + file + ")"
	}
	return fmt.Sprintf("%s (%s:%d)", name, file, line)
}

// refused prints the calls the host refused in one report of a mod's calls,
// which a program can still read in full from the event stream.
func (p *Printer) refused(calls *control.ModCalls) {
	// Gather the refused calls and the methods they belong to.
	var refused []string
	keyed := make(map[string]bool)
	for _, key := range calls.GetProfile().GetKeys() {
		if n := key.GetCounts().GetRefused(); n > 0 {
			keyed[key.GetMethod()] = true
			method := key.GetMethod()
			if method == "" {
				method = "unknown method"
			}
			refused = append(refused, fmt.Sprintf("%s %s ×%d", method, key.GetKey(), n))
		}
	}
	for _, method := range calls.GetProfile().GetMethods() {
		if n := method.GetCounts().GetRefused(); n > 0 && !keyed[method.GetMethod()] {
			refused = append(refused, fmt.Sprintf("%s ×%d", method.GetMethod(), n))
		}
	}
	if len(refused) != 0 {
		p.Mark(Warning, calls.GetMod()+": the host refused "+strings.Join(refused, ", "))
	}
}

// name follows each player's name through joins and leaves, and returns the
// name of the player who joined or left in event, safe to print on one line.
func (p *Printer) name(event *control.HostEvent) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case event.GetJoined() != nil:
		if p.names == nil {
			p.names = make(map[int32]string)
		}
		name := plaintext.Line(event.GetJoined().GetName())
		p.names[event.GetJoined().GetSlot()] = name
		return name
	case event.GetLeft() != nil:
		name := p.names[event.GetLeft().GetSlot()]
		delete(p.names, event.GetLeft().GetSlot())
		return name
	default:
		return ""
	}
}

// shown describes a message as the player sees it.
func shown(message *control.PlayerMessage) string {
	switch message.GetKind() {
	case control.MessageKind_MESSAGE_KIND_CENTER:
		return "the player sees mid-screen: " + message.GetText()
	case control.MessageKind_MESSAGE_KIND_ANNOUNCEMENT:
		return "the player sees an announcement: " + message.GetTitle() + ": " + message.GetText()
	default:
		return "the player sees in chat: " + message.GetText()
	}
}
