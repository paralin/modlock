package session

import (
	"math"
	"strconv"
	"testing"

	"github.com/paralin/modlock/src/host_app/control"
)

// TestChat gives each stream the lines it has not sent yet, wakes it on the
// next one, and skips the oldest for a stream that fell too far behind.
func TestChat(t *testing.T) {
	// A stream that starts now has nothing to send until a line is said.
	chat := NewChat()
	chat.Add(&control.PlayerChat{Text: "before"})
	lines, next, changed := chat.Since(math.MaxUint64)
	if len(lines) != 0 || next != 1 {
		t.Fatalf("a new stream got %v and starts at %d, want no line and 1", lines, next)
	}
	select {
	case <-changed:
		t.Fatal("the chat changed with no line said")
	default:
	}

	// The next line wakes it, and is sent once.
	chat.Add(&control.PlayerChat{Text: "hi"})
	<-changed
	lines, next, _ = chat.Since(next)
	if len(lines) != 1 || lines[0].GetText() != "hi" || next != 2 {
		t.Fatalf("the stream got %v and goes on at %d, want hi and 2", lines, next)
	}

	// A stream that sent none of many lines gets only the newest.
	for i := range 2 * chatKept {
		chat.Add(&control.PlayerChat{Text: strconv.Itoa(i)})
	}
	lines, next, _ = chat.Since(next)
	if len(lines) != chatKept || lines[0].GetText() != strconv.Itoa(chatKept) || next != 2+2*chatKept {
		t.Fatalf("a slow stream got %d lines from %q and goes on at %d", len(lines), lines[0].GetText(), next)
	}
}
