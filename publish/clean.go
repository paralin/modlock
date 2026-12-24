package publish

import (
	"strings"
	"unicode"
)

// cleanLine returns text as one line that is safe to print on a terminal.
// Line breaks and tabs become spaces, and cleanText's other rules apply.
func cleanLine(text string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t', '\u2028', '\u2029':
			return ' '
		default:
			return printable(r)
		}
	}, text)
}

// cleanText returns text without the characters that would let it move a
// terminal's cursor, change its colors or reorder what it shows. Line feeds
// and tabs stay.
func cleanText(text string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\t':
			return r
		default:
			return printable(r)
		}
	}, text)
}

// printable returns r, or -1 for a control character or a character that
// changes the direction of the text after it.
func printable(r rune) rune {
	if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
		return -1
	}
	return r
}

// clean makes the event's text safe to print. Players and mods write it.
func (e *PlaytestEvent) clean() {
	// Clean the fields every event has.
	e.LobbyId, e.Version = cleanLine(e.GetLobbyId()), cleanLine(e.GetVersion())

	// Clean the body's own text.
	switch body := e.GetBody().(type) {
	case *PlaytestEvent_Chat:
		body.Chat.Name, body.Chat.Text = cleanLine(body.Chat.GetName()), cleanLine(body.Chat.GetText())
	case *PlaytestEvent_Load:
		body.Load.Error = cleanText(body.Load.GetError())
	case *PlaytestEvent_Problem:
		body.Problem.ProblemId = cleanLine(body.Problem.GetProblemId())
		body.Problem.Message = cleanLine(body.Problem.GetMessage())
	case *PlaytestEvent_Presence:
		body.Presence.Name = cleanLine(body.Presence.GetName())
	case *PlaytestEvent_Lobby:
		body.Lobby.GameName = cleanLine(body.Lobby.GetGameName())
	case *PlaytestEvent_Log:
		cleanLines(body.Log.GetLines())
	}
}

// clean makes the problem's text safe to print. The mod's errors and log hold
// text players wrote.
func (p *Problem) clean() {
	// Clean the headline, the error and the log.
	p.Id, p.Version, p.Message = cleanLine(p.GetId()), cleanLine(p.GetVersion()), cleanLine(p.GetMessage())
	p.LastError = cleanText(p.GetLastError())
	cleanLines(p.GetLastLog())
	cleanLines(p.GetLobbyIds())

	// Clean the stacks.
	for _, stack := range p.GetLastSamples().GetStacks() {
		for _, frame := range stack.GetFrames() {
			frame.Function, frame.File = cleanLine(frame.GetFunction()), cleanLine(frame.GetFile())
		}
	}
}

// clean makes each problem's text safe to print.
func (r *DiagnosticsResponse) clean() {
	for _, problem := range r.GetProblems() {
		problem.clean()
	}
}

// clean makes each log line safe to print.
func (r *LogsResponse) clean() {
	for _, entry := range r.GetEntries() {
		entry.LobbyId, entry.Version = cleanLine(entry.GetLobbyId()), cleanLine(entry.GetVersion())
		entry.Line = cleanLine(entry.GetLine())
	}
}

// cleanLines cleans each of lines in place.
func cleanLines(lines []string) {
	for i, line := range lines {
		lines[i] = cleanLine(line)
	}
}
