package vconsole

import (
	"encoding/binary"
	"hash/crc32"
	"slices"
	"strings"
	"sync"

	"github.com/pkg/errors"
)

// LogCapacity is how many of the newest log lines a Log keeps.
const LogCapacity = 20_000

// Severity is how serious a log line is.
type Severity int32

// The severities, from the least serious.
const (
	// SeverityMoreDetailed marks the most detailed lines, the least serious.
	SeverityMoreDetailed Severity = iota
	// SeverityDetailed marks detailed lines.
	SeverityDetailed
	// SeverityMessage marks ordinary messages.
	SeverityMessage
	// SeverityWarning marks warnings.
	SeverityWarning
	// SeverityAssert marks failed assertions.
	SeverityAssert
	// SeverityError marks errors.
	SeverityError
)

// severityNames names each severity.
var severityNames = []string{"more_detailed", "detailed", "message", "warning", "assert", "error"}

// String returns the severity's name.
func (s Severity) String() string {
	if s < 0 || int(s) >= len(severityNames) {
		return "unknown"
	}
	return severityNames[s]
}

// ParseSeverity returns the severity called name.
func ParseSeverity(name string) (Severity, error) {
	index := slices.Index(severityNames, name)
	if index < 0 {
		return 0, errors.Errorf("%q is not a severity; use one of %s", name, strings.Join(severityNames, ", "))
	}
	return Severity(index), nil
}

// Line is one line of the game's log.
type Line struct {
	// Sequence counts the connection's lines, from 1.
	Sequence uint64
	// ChannelID identifies the log channel.
	ChannelID uint32
	// Channel is the channel's name, or its ID in hexadecimal when the game
	// did not name it.
	Channel string
	// Severity is how serious the line is.
	Severity Severity
	// Time is when the line was written, in milliseconds since the game
	// started.
	Time uint32
	// Text is the line without its line break.
	Text string
	// History is set for a line written before this connection, which the
	// game replays to each client.
	History bool
}

// Filter chooses log lines. The zero Filter chooses every line.
type Filter struct {
	// After chooses lines whose sequence is higher.
	After uint64
	// Channel chooses one channel, whatever its case.
	Channel string
	// Contains chooses lines with this text, whatever its case.
	Contains string
	// MinSeverity chooses lines at least this serious.
	MinSeverity Severity
	// NoHistory leaves out lines older than the connection.
	NoHistory bool
}

// match reports whether the filter chooses line. The markers this package
// writes to delimit a command's output are never chosen.
func (f *Filter) match(line *Line) bool {
	return line.Sequence > f.After &&
		line.Severity >= f.MinSeverity &&
		!(f.NoHistory && line.History) &&
		(f.Channel == "" || strings.EqualFold(line.Channel, f.Channel)) &&
		(f.Contains == "" || strings.Contains(strings.ToLower(line.Text), strings.ToLower(f.Contains))) &&
		!strings.Contains(line.Text, markerPrefix)
}

// Log keeps the newest lines of a connection. Readers share it without
// holding up the connection for longer than one append.
type Log struct {
	// mu guards the fields below.
	mu sync.RWMutex
	// lines is a ring once it holds LogCapacity lines: the line with sequence
	// n is at (n-1) modulo LogCapacity.
	lines []Line
	// last is the newest line's sequence.
	last uint64
	// waiting holds a wake-up channel for each reader waiting for lines.
	waiting map[chan struct{}]struct{}
}

// add numbers line, keeps it, and wakes the waiting readers without blocking.
func (l *Log) add(line Line) {
	// Number the line and keep it, over the oldest once the ring is full.
	l.mu.Lock()
	defer l.mu.Unlock()
	l.last++
	line.Sequence = l.last
	if len(l.lines) < LogCapacity {
		l.lines = append(l.lines, line)
	} else {
		l.lines[(l.last-1)%LogCapacity] = line
	}

	// Wake each reader that is not awake yet.
	for wake := range l.waiting {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// watch returns a channel that receives after lines arrive, and the function
// that ends the watch.
func (l *Log) watch() (<-chan struct{}, func()) {
	// Add a wake-up channel, and take it out again when the watch ends.
	wake := make(chan struct{}, 1)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.waiting == nil {
		l.waiting = make(map[chan struct{}]struct{})
	}
	l.waiting[wake] = struct{}{}
	return wake, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		delete(l.waiting, wake)
	}
}

// Last returns the newest line's sequence, or zero before the first line.
func (l *Log) Last() uint64 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.last
}

// after returns the kept lines whose sequence is higher than sequence.
func (l *Log) after(sequence uint64) []Line {
	// Start from the oldest line kept when the ones asked for are gone.
	l.mu.RLock()
	defer l.mu.RUnlock()
	first := max(sequence, l.last-uint64(len(l.lines)))
	lines := make([]Line, 0, l.last-first)
	for n := first; n < l.last; n++ {
		lines = append(lines, l.lines[n%LogCapacity])
	}
	return lines
}

// Newest returns up to count of the newest lines filter chooses, oldest
// first.
func (l *Log) Newest(count int, filter Filter) []Line {
	// Walk back from the newest line, stopping at the first too old.
	l.mu.RLock()
	defer l.mu.RUnlock()
	var lines []Line
	oldest := l.last - uint64(len(l.lines))
	for n := l.last; n > max(oldest, filter.After) && len(lines) < count; n-- {
		if line := &l.lines[(n-1)%LogCapacity]; filter.match(line) {
			lines = append(lines, *line)
		}
	}
	slices.Reverse(lines)
	return lines
}

// channelEntry is the size of one channel in a TagChannels payload.
const channelEntry = 58

// consoleChannel is the ID of the channel echo writes to.
var consoleChannel = ChannelID("Console")

// ChannelID returns the ID of the log channel called name: the CRC-32 of the
// name with its NUL.
func ChannelID(name string) uint32 {
	return crc32.ChecksumIEEE(append([]byte(name), 0))
}

// parseChannels reads the names of the channels in a TagChannels payload, by
// ID.
func parseChannels(payload []byte) (map[uint32]string, error) {
	// The count leads the entries.
	if len(payload) < 2 {
		return nil, errors.New("the channel list is truncated")
	}
	count, entries := int(binary.BigEndian.Uint16(payload)), payload[2:]
	if len(entries) < count*channelEntry {
		return nil, errors.New("the channel list is truncated")
	}

	// Read the ID and the name of each.
	names := make(map[uint32]string, count)
	for i := range count {
		entry := entries[i*channelEntry:][:channelEntry]
		names[binary.BigEndian.Uint32(entry)] = text(entry[24:56])
	}
	return names, nil
}

// printText is where a TagPrint payload's text starts.
const printText = 28

// parsePrint reads a TagPrint payload, leaving the channel's name, the
// sequence and the history to the client.
func parsePrint(payload []byte) (Line, error) {
	if len(payload) < printText {
		return Line{}, errors.New("a log line is truncated")
	}
	return Line{
		ChannelID: binary.BigEndian.Uint32(payload),
		Severity:  Severity(binary.BigEndian.Uint32(payload[8:])),
		Time:      binary.BigEndian.Uint32(payload[16:]),
		Text:      strings.TrimSuffix(text(payload[printText:]), "\n"),
	}, nil
}
