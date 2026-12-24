package peernet

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/aperturerobotics/go-websocket"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/pkg/errors"
)

// DevLobbyPath is where the service keeps a hosted session's dev lobby open
// for as long as its socket stays open.
const DevLobbyPath = "/api/dev-lobby"

// lobbyAnswerTimeout bounds opening the dev lobby socket and reading the
// service's answer.
const lobbyAnswerTimeout = 30 * time.Second

// hostedLobby is the dev lobby a hosted session keeps open at the service.
type hostedLobby struct {
	// req asks for the lobby; nil hosts without one.
	req *LobbyRequest
	// mods are the directories of the built mods the server runs.
	mods []string
	// secret is the join code's secret.
	secret uint64
	// rebuilt receives each rebuild of a mod the server loaded.
	rebuilt chan struct{}
	// results receives the server's answer to each configuration it adopts.
	results chan *control.ServiceResult
	// events receives the lobby's states and each configuration to adopt.
	events func(*HostEvent)

	// application follows the configurations across reconnects.
	application lobbyApplication
	// shown is the last state sent.
	shown *LobbyState
}

// show sends the lobby's state.
func (l *hostedLobby) show(state *LobbyState) {
	l.shown = state
	l.events(&HostEvent{Body: &HostEvent_Lobby{Lobby: state}})
}

// holdLobby keeps lobby open at the service until ctx ends, reporting each
// change. It opens the socket again after it drops, which resumes the lobby.
// Without a usable sign-in it waits for a new one and then opens the lobby
// again; it stops once the service refuses the lobby itself. Ending ctx closes
// the socket normally, which ends the lobby. The peer's new links use the
// lobby's relay until it returns.
func (s *Service) holdLobby(ctx context.Context, lobby *hostedLobby) {
	// Pass on each answer, but show a state only when it changed, since a
	// refresh of the relay repeats it. Drop the relay once the lobby closes.
	defer s.relay.Hold(nil)
	retry := time.Second
	answered := func(state *publish.DevLobbyState) {
		// The lobby is open, so its next drop waits the least again.
		retry = time.Second
		s.relay.Hold(state.GetRelay())
		if setup := state.GetSetup(); lobby.application.offer(setup) {
			lobby.events(&HostEvent{Body: &HostEvent_Setup{Setup: setup}})
		}
		if next := lobbyState(state); !next.EqualVT(lobby.shown) {
			lobby.show(next)
		}
	}

	// Ask for the session's lobby until it ends.
	open := &publish.DevLobbyOpen{ModName: lobby.req.GetModName(), Version: lobby.req.GetVersion(), Secret: lobby.secret}
	for {
		// Hold the lobby with the current sign-in and the newest build.
		var err error
		token := s.signIn.Read().Token
		if token != "" {
			if len(lobby.mods) != 0 {
				if manifest, err := os.ReadFile(filepath.Join(lobby.mods[0], "mod.json")); err == nil {
					open.ManifestJson = manifest
				}
			}
			err = s.holdLobbySocket(ctx, token, open, lobby.rebuilt, lobby.results, &lobby.application, answered)
		}

		// Open a rebuilt lobby at once, and wait for a new sign-in without a
		// usable one.
		var signIn *LobbyState
		switch {
		case ctx.Err() != nil, errors.Is(err, errLobbyRefused):
			return
		case errors.Is(err, errLobbyBuildChanged):
			continue
		case token == "":
			signIn = &LobbyState{State: &LobbyState_SignedOut{SignedOut: true}}
		case errors.Is(err, errRefused):
			signIn = &LobbyState{State: &LobbyState_Refused{Refused: "no lobby: you need to sign in to " + s.origin + " again; sign in with modlock login"}}
		}
		if signIn != nil {
			lobby.show(signIn)
			if !s.admission.AwaitSignIn(ctx, token) {
				return
			}
			continue
		}

		// Open it again after a growing wait.
		lobby.show(&LobbyState{State: &LobbyState_Reconnecting{Reconnecting: err.Error()}})
		select {
		//gostyle:timer backoff
		case <-time.After(retry):
		case <-ctx.Done():
			return
		}
		retry = min(retry*2, admitRetryMax)
	}
}

// errLobbyBuildChanged reopens the lobby with its rebuilt manifest.
var errLobbyBuildChanged = errors.New("the hosted build changed")

// errLobbyRefused reports that the service answered with a refusal.
var errLobbyRefused = errors.New("the service refused the lobby")

// holdLobbySocket opens one dev lobby socket with token, passes each of the
// service's states to answered, and holds the socket until it drops or ctx
// ends. It returns errLobbyRefused after a refusal.
func (s *Service) holdLobbySocket(
	ctx context.Context,
	token string,
	open *publish.DevLobbyOpen,
	changed <-chan struct{},
	results <-chan *control.ServiceResult,
	application *lobbyApplication,
	answered func(*publish.DevLobbyState),
) error {
	// Open the socket.
	dial, cancel := context.WithTimeout(ctx, lobbyAnswerTimeout)
	defer cancel()
	conn, err := dialSigned(dial, s.origin+DevLobbyPath, token, s.key)
	if err != nil {
		return err
	}
	defer conn.CloseNow()

	// Send the request. Reading on a context that ends would drop the socket
	// without a close, which only marks the host gone, so the socket reads
	// until it closes and ctx ending closes it normally.
	answer, cancelAnswer := context.WithTimeout(context.WithoutCancel(ctx), lobbyAnswerTimeout)
	defer cancelAnswer()
	data, err := open.MarshalVT()
	if err == nil {
		err = conn.Write(answer, websocket.MessageBinary, data)
	}
	if err != nil {
		return err
	}

	// Read the answer.
	state, err := readLobbyState(answer, conn)
	if err != nil {
		return err
	}
	answered(state)
	if state.GetRefused() != nil {
		return errLobbyRefused
	}

	// Replay the last adoption result if its earlier connection dropped.
	if err := application.replay(ctx, conn); err != nil {
		return err
	}

	// Read the service's later states until the socket closes.
	states := make(chan *publish.DevLobbyState)
	closed, lost := context.WithCancel(context.WithoutCancel(ctx))
	defer lost()
	go func() {
		defer lost()
		for {
			state, err := readLobbyState(closed, conn)
			if err != nil {
				return
			}
			select {
			case states <- state:
			case <-closed.Done():
				return
			}
		}
	}()

	// Ping it and pass on each state until either side closes it.
	//gostyle:timer deadline
	ticker := time.NewTicker(admitPing)
	defer ticker.Stop()
	for {
		select {
		case result := <-results:
			if err := application.send(ctx, conn, result); err != nil {
				return err
			}
		case <-changed:
			return errLobbyBuildChanged
		case <-ctx.Done():
			return conn.Close(websocket.StatusNormalClosure, "")
		case <-closed.Done():
			return errors.New("the connection to " + s.origin + " was lost")
		case state := <-states:
			answered(state)
		case <-ticker.C:
			if err := conn.Ping(closed); err != nil {
				return err
			}
		}
	}
}

// readLobbyState reads one DevLobbyState from conn.
func readLobbyState(ctx context.Context, conn *websocket.Conn) (*publish.DevLobbyState, error) {
	_, data, err := conn.Read(ctx)
	if err != nil {
		return nil, err
	}
	state := &publish.DevLobbyState{}
	return state, state.UnmarshalVT(data)
}

// lobbyState reports the service's answer as a lobby state.
func lobbyState(state *publish.DevLobbyState) *LobbyState {
	if refused := state.GetRefused(); refused != nil {
		return &LobbyState{State: &LobbyState_Refused{Refused: refused.GetMessage()}}
	}
	return &LobbyState{State: &LobbyState_Url{Url: state.GetUrl()}}
}
