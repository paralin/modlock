package play

import (
	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/peernet"
)

// hostOutput prints a hosted session's join code and lobby as they change.
type hostOutput struct {
	// out prints the lines.
	out *output.Printer
	// byCode is true with --host, which prints the join code. A lobby alone
	// keeps it to itself, since a join code needs a direct connection
	// between the PCs and a lobby does not.
	byCode bool
	// url is the open lobby's page, once one opened.
	url string
	// reconnecting is true while the lobby's socket is down.
	reconnecting bool
	// hosting is the state --json reports.
	hosting modcli.Hosting
}

// show prints what event changed, or with --json reports where hosting stands.
func (o *hostOutput) show(event *peernet.HostEvent) {
	// Keep machine output on the protobuf event stream.
	if o.out.JSON {
		o.report(event)
		return
	}

	// Print the join code if friends join by it.
	if code := event.GetJoinCode(); code != "" {
		if o.byCode {
			o.out.Mark(output.Live, "hosting; on the other PC run: modlock join "+code)
		}
		return
	}
	if paused, ok := event.GetBody().(*peernet.HostEvent_Paused); ok {
		if paused.Paused != "" {
			o.out.Mark(output.Warning, "hosting paused: "+paused.Paused)
		} else {
			o.out.Mark(output.Live, "hosting resumed")
		}
		return
	}
	lobby := event.GetLobby()
	if lobby == nil {
		return
	}

	// Print the lobby's link, or why there is none.
	switch state := lobby.GetState().(type) {
	case *peernet.LobbyState_Url:
		switch {
		case state.Url == o.url:
			o.out.Mark(output.Live, "lobby: back")
		case o.url != "":
			o.out.Mark(output.Warning, "lobby closed: the connection to hyperline.gg was lost")
			fallthrough
		default:
			o.out.Mark(output.Live, "hosting at "+state.Url)
			o.out.Mark(output.Next, "friends join from this page in the Hyperline desktop, or run: modlock join "+state.Url)
		}
		o.url, o.reconnecting = state.Url, false
	case *peernet.LobbyState_Reconnecting:
		if !o.reconnecting {
			o.out.Mark(output.Retrying, "lobby: reconnecting")
		}
		o.reconnecting = true
	case *peernet.LobbyState_Refused:
		o.out.Mark(output.Warning, state.Refused)
		o.noCode()
	case *peernet.LobbyState_SignedOut:
		// Print nothing: the admission reads the same sign-in, so the
		// hosting paused line already names modlock login, and a join code
		// needs the sign-in too.
	}
}

// noCode says how else friends can join while the lobby cannot open, unless
// the join code is already shown.
func (o *hostOutput) noCode() {
	if !o.byCode {
		o.out.Mark(output.Next, "to let friends join by code meanwhile, play with --host as well; they can join by code only over a direct connection")
	}
}

// report emits a Hosting event with the join code and the lobby's state after
// event. A lobby state the event does not change stays as it was.
func (o *hostOutput) report(event *peernet.HostEvent) {
	// Take the code or the lobby's new state.
	if code := event.GetJoinCode(); code != "" {
		o.hosting.JoinCode = code
	}
	if paused, ok := event.GetBody().(*peernet.HostEvent_Paused); ok {
		o.hosting.Paused = paused.Paused
	}
	switch state := event.GetLobby().GetState().(type) {
	case *peernet.LobbyState_Url:
		o.hosting.Lobby = &modcli.Hosting_LobbyUrl{LobbyUrl: state.Url}
	case *peernet.LobbyState_Reconnecting:
		o.hosting.Lobby = &modcli.Hosting_Reconnecting{Reconnecting: true}
	case *peernet.LobbyState_Refused:
		o.hosting.Lobby = &modcli.Hosting_Unlisted{Unlisted: state.Refused}
	case *peernet.LobbyState_SignedOut:
		o.hosting.Lobby = &modcli.Hosting_Unlisted{Unlisted: "sign in with modlock login to list it on hyperline.gg"}
	}

	// Report once the code is known, since players join by it or the lobby.
	if o.hosting.JoinCode != "" {
		o.out.Emit(&modcli.Event{Body: &modcli.Event_Hosting{Hosting: o.hosting.CloneVT()}})
	}
}
