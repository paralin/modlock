package output

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/publish"
)

// Playtest prints a batch of a linked mod's events in one write, and reports a
// write that failed so the batch is printed again.
func (p *Printer) Playtest(events []*publish.PlaytestEvent) error {
	// Describe each event.
	var text strings.Builder
	for _, event := range events {
		if event.GetBody() == nil {
			continue
		}
		if !p.JSON {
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
