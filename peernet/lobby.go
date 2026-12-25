package peernet

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/aperturerobotics/go-websocket"
	"github.com/paralin/modlock/peernet/internal/adoption"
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

// errLobbyBuildChanged reopens the lobby with its rebuilt manifest.
var errLobbyBuildChanged = errors.New("the hosted build changed")

// errLobbyRefused reports that the service answered with a refusal.
var errLobbyRefused = errors.New("the service refused the lobby")

// lobby keeps a hosted session's dev lobby open at the service.
type lobby struct {
	// service is the peer that hosts the session.
	service *Service
	// open asks for the session's lobby.
	open *publish.DevLobbyOpen
	// manifest is the path of the hosted mod's manifest, or empty without one.
	manifest string
	// reloaded receives a value after the server reloads its mods.
	reloaded <-chan struct{}
	// applied receives the result of each setup the server applied.
	applied <-chan *control.ServiceResult
	// setups follows the setups the store offers.
	setups adoption.Application
	// send receives each change of the lobby and each new setup.
	send func(*HostEvent)
	// last is the state reported last.
	last *LobbyState
	// retry is the wait before a dropped socket opens again.
	retry time.Duration
}

// newLobby constructs the lobby req asks for, for the guests of server.
func newLobby(s *Service, req *LobbyRequest, server *hostedServer, send func(*HostEvent)) *lobby {
	return &lobby{
		service:  s,
		open:     &publish.DevLobbyOpen{ModName: req.GetModName(), Version: req.GetVersion(), Secret: server.guests.session},
		manifest: server.manifest,
		reloaded: server.reloaded,
		applied:  server.applied,
		send:     send,
		retry:    time.Second,
	}
}

// start holds the lobby beside its session until ctx ends. The returned call
// ends the session with end and waits for the lobby to close. Ending the
// session first frees a lobby that waits for room to send.
func (l *lobby) start(ctx context.Context, end context.CancelFunc) func() {
	var closed sync.WaitGroup
	closed.Go(func() { l.hold(ctx) })
	return func() {
		end()
		closed.Wait()
	}
}

// hold keeps the lobby open until ctx ends, reporting each change. It opens
// the socket again after it drops, which resumes the lobby. Without a usable
// sign-in it waits for a new one and then opens the lobby again; it stops once
// the service refuses the lobby itself. Ending ctx closes the socket normally,
// which ends the lobby. The peer's new links use the lobby's relay until it
// returns.
func (l *lobby) hold(ctx context.Context) {
	defer l.service.relay.Hold(nil)
	for {
		// Wait for a sign-in while there is none.
		token := l.service.signIn.Read().Token
		if token == "" {
			l.report(&LobbyState{State: &LobbyState_SignedOut{SignedOut: true}})
			if !l.service.admission.AwaitSignIn(ctx, token) {
				return
			}
			continue
		}

		// Hold the lobby with it, showing the mod's newest build.
		if manifest, err := os.ReadFile(l.manifest); err == nil {
			l.open.ManifestJson = manifest
		}
		err := l.holdSocket(ctx, token, l.answered)
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, errLobbyBuildChanged):
			continue
		case errors.Is(err, errRefused):
			l.report(&LobbyState{State: &LobbyState_Refused{Refused: "no lobby: you need to sign in to " + l.service.origin + " again; sign in with modlock login"}})
			if !l.service.admission.AwaitSignIn(ctx, token) {
				return
			}
			continue
		case errors.Is(err, errLobbyRefused):
			return
		}

		// Open it again after a growing wait.
		l.report(&LobbyState{State: &LobbyState_Reconnecting{Reconnecting: err.Error()}})
		select {
		//gostyle:timer backoff
		case <-time.After(l.retry):
		case <-ctx.Done():
			return
		}
		l.retry = min(l.retry*2, admitRetryMax)
	}
}

// report sends where the lobby stands.
func (l *lobby) report(state *LobbyState) {
	l.last = state
	l.send(&HostEvent{Body: &HostEvent_Lobby{Lobby: state}})
}

// answered takes one state from the service: its relay for the peer's links,
// a new setup for the server, and the lobby's own state when it changed, since
// a refresh of the relay repeats it.
func (l *lobby) answered(state *publish.DevLobbyState) {
	l.retry = time.Second
	l.service.relay.Hold(state.GetRelay())
	if setup := state.GetSetup(); l.setups.Offer(setup) {
		l.send(&HostEvent{Body: &HostEvent_Setup{Setup: setup}})
	}
	if next := lobbyState(state); !next.EqualVT(l.last) {
		l.report(next)
	}
}

// holdSocket opens one dev lobby socket with token, passes each of the
// service's states to answered, and holds the socket until it drops or ctx
// ends. It returns errLobbyRefused after a refusal.
func (l *lobby) holdSocket(ctx context.Context, token string, answered func(*publish.DevLobbyState)) error {
	// Open the socket and take the service's answer.
	conn, state, err := l.openSocket(ctx, token)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	answered(state)
	if state.GetRefused() != nil {
		return errLobbyRefused
	}

	// Replay the last adoption result if its earlier connection dropped.
	if err := l.setups.Replay(ctx, conn); err != nil {
		return err
	}

	// Read the service's later states until the socket closes.
	closed, lost := context.WithCancel(context.WithoutCancel(ctx))
	defer lost()
	states := readLobbyStates(closed, conn, lost)

	// Ping it and pass on each state until either side closes it.
	//gostyle:timer deadline
	ticker := time.NewTicker(admitPing)
	defer ticker.Stop()
	for {
		select {
		case result := <-l.applied:
			if err := l.setups.Send(ctx, conn, result); err != nil {
				return err
			}
		case <-l.reloaded:
			return errLobbyBuildChanged
		case <-ctx.Done():
			return conn.Close(websocket.StatusNormalClosure, "")
		case <-closed.Done():
			return errors.New("the connection to " + l.service.origin + " was lost")
		case state := <-states:
			answered(state)
		case <-ticker.C:
			if err := conn.Ping(closed); err != nil {
				return err
			}
		}
	}
}

// openSocket opens a dev lobby socket with token, asks for the lobby and
// returns the service's answer. The caller closes the socket.
func (l *lobby) openSocket(ctx context.Context, token string) (*websocket.Conn, *publish.DevLobbyState, error) {
	// Open the socket.
	dial, cancel := context.WithTimeout(ctx, lobbyAnswerTimeout)
	defer cancel()
	conn, err := dialSigned(dial, l.service.origin+DevLobbyPath, token, l.service.key)
	if err != nil {
		return nil, nil, err
	}

	// Ask and read the answer. Reading on a context that ends would drop the
	// socket without a close, which only marks the host gone, so the socket
	// reads until it closes and ctx ending closes it normally.
	answer, cancelAnswer := context.WithTimeout(context.WithoutCancel(ctx), lobbyAnswerTimeout)
	defer cancelAnswer()
	data, err := l.open.MarshalVT()
	if err == nil {
		err = conn.Write(answer, websocket.MessageBinary, data)
	}
	var state *publish.DevLobbyState
	if err == nil {
		state, err = readLobbyState(answer, conn)
	}
	if err != nil {
		conn.CloseNow()
		return nil, nil, err
	}
	return conn, state, nil
}

// readLobbyStates returns the states the service sends on conn. It reads
// them until the socket closes or ctx ends, and then calls lost.
func readLobbyStates(ctx context.Context, conn *websocket.Conn, lost func()) <-chan *publish.DevLobbyState {
	states := make(chan *publish.DevLobbyState)
	go func() {
		defer lost()
		for {
			state, err := readLobbyState(ctx, conn)
			if err != nil {
				return
			}
			select {
			case states <- state:
			case <-ctx.Done():
				return
			}
		}
	}()
	return states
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
