package publish

import "github.com/paralin/modlock/internal/terminal/plaintext"

// clean makes the event's text safe to print. Players and mods write it.
func (e *PlaytestEvent) clean() {
	// Clean the fields every event has.
	e.LobbyId, e.Version = plaintext.Line(e.GetLobbyId()), plaintext.Line(e.GetVersion())

	// Clean the body's own text.
	switch body := e.GetBody().(type) {
	case *PlaytestEvent_Chat:
		body.Chat.Name, body.Chat.Text = plaintext.Line(body.Chat.GetName()), plaintext.Line(body.Chat.GetText())
	case *PlaytestEvent_Load:
		body.Load.Error = plaintext.Text(body.Load.GetError())
	case *PlaytestEvent_Problem:
		body.Problem.ProblemId = plaintext.Line(body.Problem.GetProblemId())
		body.Problem.Message = plaintext.Line(body.Problem.GetMessage())
	case *PlaytestEvent_Presence:
		body.Presence.Name = plaintext.Line(body.Presence.GetName())
	case *PlaytestEvent_Lobby:
		body.Lobby.GameName = plaintext.Line(body.Lobby.GetGameName())
	case *PlaytestEvent_Log:
		cleanLines(body.Log.GetLines())
	}
}

// clean makes the problem's text safe to print. The mod's errors and log hold
// text players wrote.
func (p *Problem) clean() {
	// Clean the headline, the error and the log.
	p.Id, p.Version, p.Message = plaintext.Line(p.GetId()), plaintext.Line(p.GetVersion()), plaintext.Line(p.GetMessage())
	p.LastError = plaintext.Text(p.GetLastError())
	cleanLines(p.GetLastLog())
	cleanLines(p.GetLobbyIds())

	// Clean the stacks.
	for _, stack := range p.GetLastSamples().GetStacks() {
		for _, frame := range stack.GetFrames() {
			frame.Function, frame.File = plaintext.Line(frame.GetFunction()), plaintext.Line(frame.GetFile())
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
		entry.LobbyId, entry.Version = plaintext.Line(entry.GetLobbyId()), plaintext.Line(entry.GetVersion())
		entry.Line = plaintext.Line(entry.GetLine())
	}
}

// cleanLines cleans each of lines in place.
func cleanLines(lines []string) {
	for i, line := range lines {
		lines[i] = plaintext.Line(line)
	}
}
