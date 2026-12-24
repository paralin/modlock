package peernet

import (
	"context"
	"os"
	"path/filepath"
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

// holdLobby keeps a dev lobby for the hosted session secret open at the
// service until ctx ends, reporting each change. It opens the socket again
// after it drops, which resumes the lobby. Without a usable sign-in it waits
// for a new one and then opens the lobby again; it stops once the service
// refuses the lobby itself. Ending ctx closes the socket normally, which ends
// the lobby. The peer's new links use the lobby's relay until it returns.
func (s *Service) holdLobby(
	ctx context.Context,
	req *LobbyRequest,
	mods []string,
	changed <-chan struct{},
	results <-chan *control.ServiceResult,
	secret uint64,
	report func(*LobbyState),
	setup func(*control.ServiceReply),
) {
	// Ask for the session's lobby, and drop its relay once it closes.
	open := &publish.DevLobbyOpen{ModName: req.GetModName(), Version: req.GetVersion(), Secret: secret}
	defer s.relay.Hold(nil)
	retry := time.Second
	var last *LobbyState
	application := &adoption.Application{}
	for {
		// Hold the lobby with the current sign-in, reporting only changes,
		// since a refresh of the relay repeats the lobby's state.
		token := s.signIn.Read().Token
		if token == "" {
			last = &LobbyState{State: &LobbyState_SignedOut{SignedOut: true}}
			report(last)
			if !s.admission.AwaitSignIn(ctx, token) {
				return
			}
			continue
		}
		if len(mods) != 0 {
			if manifest, err := os.ReadFile(filepath.Join(mods[0], "mod.json")); err == nil {
				open.ManifestJson = manifest
			}
		}
		err := s.holdLobbySocket(ctx, token, open, changed, results, application, func(state *publish.DevLobbyState) {
			retry = time.Second
			s.relay.Hold(state.GetRelay())
			if next := state.GetSetup(); application.Offer(next) {
				setup(next)
			}
			if next := lobbyState(state); !next.EqualVT(last) {
				last = next
				report(next)
			}
		})
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, errLobbyBuildChanged):
			continue
		case errors.Is(err, errRefused):
			last = &LobbyState{State: &LobbyState_Refused{Refused: "no lobby: you need to sign in to " + s.origin + " again; sign in with modlock login"}}
			report(last)
			if !s.admission.AwaitSignIn(ctx, token) {
				return
			}
			continue
		case errors.Is(err, errLobbyRefused):
			return
		}

		// Open it again after a growing wait.
		last = &LobbyState{State: &LobbyState_Reconnecting{Reconnecting: err.Error()}}
		report(last)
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
	application *adoption.Application,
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
	if err := application.Replay(ctx, conn); err != nil {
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
			if err := application.Send(ctx, conn, result); err != nil {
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
