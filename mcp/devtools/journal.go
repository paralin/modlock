package devtools

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/paralin/modlock/mcp"
	"github.com/paralin/modlock/src/host_app/control"
)

// journalLimit is how many of the newest events the journal keeps.
const journalLimit = 5000

// entry is one thing that happened in a dev server.
type entry struct {
	// sequence counts entries from one, across every server of the tools.
	sequence uint64
	// at is when it happened.
	at time.Time
	// kind is one of the kinds mod_log takes.
	kind string
	// mod is the mod it concerns, or empty.
	mod string
	// text describes it.
	text string
}

// String formats the entry as one line, or as several for a text with line
// breaks, of which each further one is indented.
func (e *entry) String() string {
	head := fmt.Sprintf("%d %s %s", e.sequence, e.at.Format("15:04:05.000"), e.kind)
	if e.mod != "" {
		head += " [" + e.mod + "]"
	}
	return head + " " + strings.ReplaceAll(e.text, "\n", "\n    ")
}

// journal keeps the newest entries for any number of readers.
type journal struct {
	// mu guards the fields below.
	mu sync.Mutex
	// entries are in order, and at most twice the limit.
	entries []entry
	// last is the newest entry's sequence.
	last uint64
	// changed closes when an entry arrives, or is nil while nobody waits.
	changed chan struct{}
}

// add keeps one entry.
func (j *journal) add(kind, mod, text string) {
	// Make room by dropping the older half at once.
	j.mu.Lock()
	defer j.mu.Unlock()
	if len(j.entries) == 2*journalLimit {
		j.entries = slices.Delete(j.entries, 0, journalLimit)
	}

	// Keep the entry, and wake whoever waits for one.
	j.last++
	j.entries = append(j.entries, entry{sequence: j.last, at: time.Now(), kind: kind, mod: mod, text: text})
	if j.changed != nil {
		close(j.changed)
		j.changed = nil
	}
}

// sequence returns the newest entry's sequence.
func (j *journal) sequence() uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.last
}

// read returns up to count of the newest entries after the sequence after that
// match chooses, oldest first, and how many older ones it left out. The
// channel closes when another entry arrives.
func (j *journal) read(count int, after uint64, match func(*entry) bool) ([]entry, int, <-chan struct{}) {
	// Walk back from the newest.
	j.mu.Lock()
	defer j.mu.Unlock()
	var chosen []entry
	omitted := 0
	for i := len(j.entries) - 1; i >= 0 && j.entries[i].sequence > after; i-- {
		switch {
		case !match(&j.entries[i]):
		case len(chosen) < count:
			chosen = append(chosen, j.entries[i])
		default:
			omitted++
		}
	}
	slices.Reverse(chosen)

	// Ask to be woken by the next one.
	if j.changed == nil {
		j.changed = make(chan struct{})
	}
	return chosen, omitted, j.changed
}

// await reads as read does, waiting until ctx ends for the first entry when
// there is none.
func (j *journal) await(ctx context.Context, count int, after uint64, match func(*entry) bool) ([]entry, int) {
	for {
		chosen, omitted, changed := j.read(count, after, match)
		if len(chosen) != 0 {
			return chosen, omitted
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return nil, 0
		}
	}
}

// record keeps an event a person would follow. It leaves out what changes with
// every frame, such as the mods' interfaces.
func (j *journal) record(event *control.HostEvent) {
	switch body := event.GetBody().(type) {
	case *control.HostEvent_Ready:
		j.add("ready", "", strings.TrimSpace("players can join "+body.Ready.GetMap()))
	case *control.HostEvent_Started:
		what := "started"
		if body.Started.GetReloaded() {
			what = "reloaded"
		}
		j.add("started", body.Started.GetMod(), what)
	case *control.HostEvent_Failed:
		j.add("failed", body.Failed.GetMod(), body.Failed.GetError())
	case *control.HostEvent_Log:
		j.add("log", body.Log.GetMod(), body.Log.GetText())
	case *control.HostEvent_Message:
		what := "chat"
		switch body.Message.GetKind() {
		case control.MessageKind_MESSAGE_KIND_CENTER:
			what = "center text"
		case control.MessageKind_MESSAGE_KIND_ANNOUNCEMENT:
			what = "announcement " + body.Message.GetTitle()
		}
		j.add("message", body.Message.GetMod(), fmt.Sprintf("%s to slot %d: %s", what, body.Message.GetSlot(), body.Message.GetText()))
	case *control.HostEvent_Chat:
		j.add("chat", "", fmt.Sprintf("%s (slot %d): %s", body.Chat.GetName(), body.Chat.GetSlot(), body.Chat.GetText()))
	case *control.HostEvent_Joined:
		j.add("player", "", fmt.Sprintf("%s joined in slot %d", body.Joined.GetName(), body.Joined.GetSlot()))
	case *control.HostEvent_Left:
		j.add("player", "", fmt.Sprintf("slot %d left", body.Left.GetSlot()))
	case *control.HostEvent_CommandFailed:
		j.add("command_failed", "", body.CommandFailed.GetLine()+": "+body.CommandFailed.GetReason())
	case *control.HostEvent_SlowFrame:
		// The report names the slowest frame's time, calls and stacks.
		if report, err := body.SlowFrame.GetReport().MarshalJSON(); err == nil {
			j.add("slow_frame", body.SlowFrame.GetMod(), string(report))
		}
	case *control.HostEvent_Calls:
		// Keep only calls the host refused, which show a mistake in the mod.
		for _, method := range body.Calls.GetProfile().GetMethods() {
			if refused := method.GetCounts().GetRefused(); refused != 0 {
				j.add("refused", body.Calls.GetMod(), fmt.Sprintf("the host refused %s %d times", method.GetMethod(), refused))
			}
		}
	}
}

// defaultLines is how many lines the log tools return by default.
const defaultLines = 100

// logArgs are mod_log's arguments.
type logArgs struct {
	// After leaves out entries up to this sequence.
	After uint64 `json:"after,omitempty" doc:"Read only lines with a higher sequence."`
	// Kinds are the kinds to read, or empty for all.
	Kinds []string `json:"kinds,omitempty" doc:"Read only these kinds: ready, started, failed, log, message, chat, player, command_failed, slow_frame, refused."`
	// Mod is the only mod to read, or empty for all.
	Mod string `json:"mod,omitempty" doc:"Read only one mod's lines."`
	// Contains is text each entry must hold, whatever its case.
	Contains string `json:"contains,omitempty" doc:"Read only lines with this text, whatever its case."`
	// Limit is the most entries to return, or zero for defaultLines.
	Limit int `json:"limit,omitempty" min:"1" max:"1000" doc:"The most lines to return, the newest ones. Default: 100."`
	// WaitSeconds bounds the wait for a first entry.
	WaitSeconds float64 `json:"wait_seconds,omitempty" min:"0" max:"600" doc:"How long to wait for a line when there is none yet."`
}

// modLog reads the journal.
func (t *Tools) modLog(ctx context.Context, args logArgs) (*mcp.Result, error) {
	// Choose the lines.
	contains := strings.ToLower(args.Contains)
	limited, done := context.WithTimeout(ctx, seconds(args.WaitSeconds))
	defer done()
	entries, omitted := t.journal.await(limited, cmp.Or(args.Limit, defaultLines), args.After, func(e *entry) bool {
		return (len(args.Kinds) == 0 || slices.Contains(args.Kinds, e.kind)) &&
			(args.Mod == "" || e.mod == args.Mod) &&
			strings.Contains(strings.ToLower(e.text), contains)
	})

	// Print them.
	lines := make([]string, len(entries))
	for i := range entries {
		lines[i] = entries[i].String()
	}
	return logResult(lines, omitted, t.journal.sequence()), nil
}

// logResult returns a log's chosen lines, after how many older ones were left
// out, or says there are none so far.
func logResult(lines []string, omitted int, last uint64) *mcp.Result {
	if len(lines) == 0 {
		return mcp.Text("no such lines up to sequence " + strconv.FormatUint(last, 10))
	}
	if omitted != 0 {
		lines = append([]string{"(" + strconv.Itoa(omitted) + " older lines left out)"}, lines...)
	}
	return mcp.Text(strings.Join(lines, "\n"))
}
