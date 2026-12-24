package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/profile"
	"github.com/pkg/errors"
)

// printer reports progress as text for a person or, with --json, as one
// cli.Event per line on standard output for a program.
type printer struct {
	// json selects the event lines.
	json bool
	// brief keeps a person's output to short lines, for host and join: no
	// header or fields, and progress without its symbol.
	brief bool
	// color and errColor are true when standard output and standard error
	// show color.
	color, errColor bool
	// current is the running CLI version.
	current string
	// watchers also receive every event the printer reports. Add them with
	// tap before the first report.
	watchers []func(*cli.Event)

	// mu keeps lines from the build and the server whole, and guards the
	// fields below.
	mu sync.Mutex
	// session is true for a dev or play command, whose header carries the
	// update notice, and headed once that header printed.
	session, headed bool
	// latest is a newer release an update check found, and noticed is true
	// once the person was told about it.
	latest  string
	noticed bool
	// mod is the mod that started or reloaded last, which takes console lines.
	mod string
	// names holds each joined player's name by slot.
	names map[int32]string
}

// configure selects the command's output policy before reports can start.
func (p *printer) configure(json bool, command string) {
	p.json = json
	p.color, p.errColor = !json && colorful(os.Stdout), colorful(os.Stderr)
	p.brief = command == "join" || command == "login" || command == "logout"
}

// header prints the session banner (CLI version, subcommand, target, and any pending update notice).
func (p *printer) header(command, name string) {
	// A program reads the events instead.
	if p.json {
		return
	}

	// Name the session, unless brief.
	p.mu.Lock()
	p.session, p.headed = true, true
	if p.brief {
		p.mu.Unlock()
		p.notice()
		return
	}
	_, _ = os.Stdout.WriteString("\n  " + paint(p.color, bold, "modlock "+p.current) + paint(p.color, dim, "  "+command+" "+name) + "\n\n")
	p.mu.Unlock()
	p.notice()
}

// field prints one labeled fact a person may need, such as an address.
// Brief output leaves it out.
func (p *printer) field(label, value string) {
	switch {
	case p.json:
		p.note(strings.TrimSpace(label)+":", value)
		return
	case p.brief:
		return
	}
	p.line(fmt.Sprintf("  %s %s", paint(p.color, dim, fmt.Sprintf("%-8s", label)), value))
}

// mark prints one line of a session's progress after a symbol in t. Brief
// output keeps the symbol only for a warning or a failure, and starts the
// line with a capital.
func (p *printer) mark(symbol string, t tone, text string) {
	switch {
	case p.json:
		p.note(text)
	case p.brief && t != yellow && t != red:
		first, size := utf8.DecodeRuneInString(text)
		p.line(string(unicode.ToUpper(first)) + text[size:])
	default:
		p.line(p.pad() + paint(p.color, t, symbol) + " " + text)
	}
}

// pad returns the indent of a session's lines, which brief output leaves out.
func (p *printer) pad() string {
	if p.brief {
		return ""
	}
	return "  "
}

// line prints text as one whole line on standard output.
func (p *printer) line(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _ = os.Stdout.WriteString(text + "\n")
}

// update reports latest, a newer release than the running one. A program
// gets an event at once. A person reading a session gets a framed notice in
// its header, or as soon as it is known after that; anyone else gets a line
// when the command ends.
func (p *printer) update(latest string) {
	// Keep the newest release found.
	p.mu.Lock()
	p.latest, p.noticed = latest, false
	headed := p.headed
	p.mu.Unlock()

	// Tell a program, or a session already under way.
	if p.json {
		p.emit(&cli.Event{Body: &cli.Event_Update{Update: &cli.Update{Current: p.current, Latest: latest}}})
		return
	}
	if headed {
		p.notice()
	}
}

// notice tells a person on a terminal about the newer release, once.
func (p *printer) notice() {
	// Tell only a person, about a release not yet noticed.
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.json || p.latest == "" || p.noticed || !terminal(os.Stderr) {
		return
	}
	p.noticed = true

	// Frame it in a session, or keep it to one line after another command.
	paintErr := func(t tone, text string) string { return paint(p.errColor, t, text) }
	if !p.session {
		_, _ = fmt.Fprintf(os.Stderr, "%s modlock %s is out, and this is %s; run %s to install it\n",
			paintErr(yellow, "!"), paintErr(bold, p.latest), p.current, paintErr(cyan, "modlock update"))
		return
	}
	box := frame([]string{
		"modlock " + paintErr(bold+";"+green, p.latest) + " is out, and this is " + paintErr(dim, p.current),
		"run " + paintErr(cyan, "modlock update") + " to install it",
		paintErr(dim, "modlock config set update-check off stops this check"),
	}, func(edge string) string { return paintErr(yellow, edge) })
	_, _ = os.Stderr.WriteString(indent(box) + "\n")
}

// note prints one line of progress.
func (p *printer) note(parts ...any) {
	// Send the line as an event to a program.
	text := fmt.Sprintln(parts...)
	if p.json {
		p.emit(&cli.Event{Body: &cli.Event_Note{Note: text[:len(text)-1]}})
		return
	}

	// Print the line for a person.
	p.line(text[:len(text)-1])
}

// building reports that a build of the project in dir started.
func (p *printer) building(dir string) {
	event := &cli.Event{Body: &cli.Event_Building{Building: &cli.Building{Dir: dir}}}
	p.observe(event)
	if p.json {
		p.emit(event)
	}
}

// built reports the build of the project in dir that ended with err.
func (p *printer) built(dir string, err error) {
	// Describe the result and locate each problem.
	built := &cli.Built{Dir: dir, Ok: err == nil}
	if err != nil {
		built.Error = err.Error()
	}
	var failed *project.CheckError
	if errors.As(err, &failed) {
		built.Diagnostics = failed.Diagnostics
	}
	event := &cli.Event{Body: &cli.Event_Built{Built: built}}
	p.observe(event)

	// A person reads the tools' own output for problems, and a session marks
	// each good build.
	p.mu.Lock()
	session := p.session
	p.mu.Unlock()
	switch {
	case p.json:
		p.emit(event)
	case session && err == nil && !p.brief:
		p.mark("✓", green, "built "+filepath.Base(dir))
	}
}

// published reports a release the provider recorded at location.
func (p *printer) published(provider string, release *publish.Release, location string) {
	if p.json {
		p.emit(&cli.Event{Body: &cli.Event_Published{Published: &cli.Published{
			Provider: provider,
			Release:  release,
			Location: location,
		}}})
	}
}

// linked reports a new playtest link, without its key.
func (p *printer) linked(link *publish.Link) {
	// Give a program the fields.
	if p.json {
		p.emit(&cli.Event{Body: &cli.Event_Linked{Linked: &cli.Linked{
			Slug: link.GetSlug(), ModName: link.GetModName(), Repository: link.GetRepository(),
		}}})
		return
	}

	// Tell a person the same.
	p.note("linked to " + link.GetModName() + " (" + link.GetSlug() + ")")
	if link.GetRepository() != "" {
		p.note("source: " + link.GetRepository())
	}
}

// playtest prints a batch of a linked mod's events in one write, and reports a
// write that failed so the batch is printed again.
func (p *printer) playtest(events []*publish.PlaytestEvent) error {
	// Describe each event.
	var text strings.Builder
	for _, event := range events {
		if event.GetBody() == nil {
			continue
		}
		if !p.json {
			text.WriteString(describePlaytest(event) + "\n")
			continue
		}
		data, err := (&cli.Event{Body: &cli.Event_Playtest{Playtest: event}}).MarshalJSON()
		if err != nil {
			return err
		}
		text.Write(append(data, '\n'))
	}

	// Write them whole.
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err := os.Stdout.WriteString(text.String())
	return err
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

// sandbox reports that the session runs in the sandbox, and why.
func (p *printer) sandbox(reason string) {
	event := &cli.Event{Body: &cli.Event_Sandbox{Sandbox: &cli.Sandbox{Reason: reason}}}
	p.observe(event)
	if p.json {
		p.emit(event)
		return
	}
	p.mark("●", yellow, reason+"; running the mods in the sandbox, without the game, with a stand-in player")
	p.field("input", "type a command, such as /hello, and press Enter to send it as the player")
	p.field("run", runHint)
}

// host reports one event from the server.
func (p *printer) host(event *control.HostEvent) {
	// Send every event, interface changes included, to a program.
	wrapped := &cli.Event{Body: &cli.Event_Host{Host: event}}
	p.observe(wrapped)
	if started := event.GetStarted(); started != nil {
		p.mu.Lock()
		p.mod = started.GetMod()
		p.mu.Unlock()
	}
	if p.json {
		p.emit(wrapped)
		return
	}

	// Describe the events a person follows.
	switch name := p.name(event); {
	case event.GetReady() != nil && event.GetReady().GetMap() == "":
		p.mark("●", green, "ready")
	case event.GetReady() != nil:
		p.mark("●", green, "server ready on "+event.GetReady().GetMap())
	case event.GetJoined() != nil:
		p.mark("→", cyan, name+" joined")
	case event.GetLeft() != nil && name != "":
		p.mark("←", dim, name+" left")
	case event.GetChat() != nil:
		p.line(p.pad() + paint(p.color, bold, event.GetChat().GetName()+":") + " " + event.GetChat().GetText())
	case event.GetStarted() != nil && event.GetStarted().GetReloaded():
		p.mark("↻", cyan, event.GetStarted().GetMod()+" reloaded")
	case event.GetStarted() != nil:
		p.mark("✓", green, event.GetStarted().GetMod()+" started")
	case event.GetLog() != nil:
		p.line(p.pad() + paint(p.color, dim, "["+event.GetLog().GetMod()+"]") + " " + event.GetLog().GetText())
	case event.GetMessage() != nil:
		p.line(p.pad() + paint(p.color, dim, "["+event.GetMessage().GetMod()+"]") + " " + shown(event.GetMessage()))
	case event.GetFailed() != nil:
		p.failed(event.GetFailed().GetMod(), event.GetFailed().GetError())
	case event.GetCalls() != nil:
		p.refused(event.GetCalls())
	case event.GetCalled() != nil:
		p.called(event.GetCalled())
	case event.GetSlowFrame() != nil:
		p.slowFrame(event.GetSlowFrame())
	case event.GetCommandFailed() != nil:
		p.mark("!", yellow, event.GetCommandFailed().GetLine()+": "+event.GetCommandFailed().GetReason())
	}
}

// runHint tells a person how to reach a mod's console.
const runHint = "start a line with > to run it in a Python mod, such as > modlock.players()"

// started returns the mod that started or reloaded last, or empty before
// the first one.
func (p *printer) started() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mod
}

// called prints what a console line showed, or why it did not run. A mod
// whose language has no console serves no such service.
func (p *printer) called(result *control.ModCallResult) {
	switch failure := result.GetError(); {
	case strings.Contains(failure, "serves no service"):
		p.mark("!", yellow, result.GetMod()+" has no console; a mod written in Python has one")
	case failure != "":
		p.mark("✗", red, failure)
	case len(result.GetPayload()) != 0:
		for _, line := range strings.Split(strings.TrimRight(string(result.GetPayload()), "\n"), "\n") {
			p.line(p.pad() + line)
		}
	}
}

// slowFrame prints one report of a mod's slow frames: the slowest frame, and
// below it the call stacks most samples found, innermost call first. A frame
// that ended before the first sample has no stacks.
func (p *printer) slowFrame(slow *control.ModSlowFrame) {
	// Describe the frame and its share of host work.
	report := slow.GetReport()
	text := fmt.Sprintf("%s: a frame took %d ms", slow.GetMod(), (report.GetTookMicros()+500)/1000)
	if host := report.GetHostMicros(); host >= 1000 {
		text += fmt.Sprintf(", %d ms of it in host calls", (host+500)/1000)
	}
	if report.GetSkipped() > 0 {
		text += fmt.Sprintf(", and the mod skipped %d of %d frames to repay slow ones", report.GetSkipped(), report.GetFrames())
	}
	p.mark("!", yellow, text)
	samples := report.GetSamples()
	for _, stack := range samples.GetStacks() {
		line := fmt.Sprintf("%d of %d samples in %s", stack.GetSamples(), samples.GetTotal(), describeFrames(stack.GetFrames(), 4))
		p.line(p.pad() + "  " + paint(p.color, dim, line))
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
		name := frame.GetFunction()
		if name == "" {
			name = "<anonymous>"
		}
		if file := frame.GetFile(); file != "" {
			if rel, err := filepath.Rel(wd, file); err == nil && filepath.IsAbs(file) && filepath.IsLocal(rel) {
				file = filepath.ToSlash(rel)
			}
			name += " (" + file
			if frame.GetLine() > 0 {
				name += fmt.Sprintf(":%d", frame.GetLine())
			}
			name += ")"
		}
		parts = append(parts, name)
	}
	return strings.Join(parts, " < ")
}

// refused prints the calls the host refused in one report of a mod's calls,
// which a program can still read in full from the event stream.
func (p *printer) refused(calls *control.ModCalls) {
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
		p.mark("!", yellow, calls.GetMod()+": the host refused "+strings.Join(refused, ", "))
	}
}

// name follows each player's name through joins and leaves, and returns the
// name of the player who joined or left in event.
func (p *printer) name(event *control.HostEvent) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case event.GetJoined() != nil:
		if p.names == nil {
			p.names = make(map[int32]string)
		}
		p.names[event.GetJoined().GetSlot()] = event.GetJoined().GetName()
		return event.GetJoined().GetName()
	case event.GetLeft() != nil:
		name := p.names[event.GetLeft().GetSlot()]
		delete(p.names, event.GetLeft().GetSlot())
		return name
	default:
		return ""
	}
}

// failed prints a failure on standard error, naming the mod when there is
// one.
func (p *printer) failed(mod, text string) {
	if mod != "" {
		text = mod + ": " + text
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _ = os.Stderr.WriteString(p.pad() + paint(p.errColor, red, "✗") + " " + text + "\n")
}

// indent moves each line of text two columns right.
func indent(text string) string {
	return "  " + strings.ReplaceAll(strings.TrimSuffix(text, "\n"), "\n", "\n  ") + "\n"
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

// tap adds watch to the watchers. Call it before the first report.
func (p *printer) tap(watch func(*cli.Event)) {
	p.watchers = append(p.watchers, watch)
}

// observe passes event to each watcher.
func (p *printer) observe(event *cli.Event) {
	for _, watch := range p.watchers {
		watch(event)
	}
}

// emit writes event as one JSON line.
func (p *printer) emit(event *cli.Event) {
	// Encode the event.
	data, err := event.MarshalJSON()
	if err != nil {
		return
	}

	// Write the line whole.
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _ = os.Stdout.Write(append(data, '\n'))
}

// build builds the project in mode, reporting the build's start and result.
// Tool output goes to standard error.
func (p *printer) build(ctx context.Context, opened *project.Project, mode project.Mode) error {
	// Build with the installed game's files, so the project's style sheets
	// record the stock images they name.
	p.building(opened.Dir)
	if opened.Stock == nil {
		opened.Stock = stockFiles()
	}
	err := opened.Build(ctx, os.Stderr, mode)
	p.built(opened.Dir, err)
	return err
}
