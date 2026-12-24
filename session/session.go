package session

import (
	"cmp"
	"context"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/controllers"
	"github.com/paralin/modlock/src/wasm/players"
	"github.com/pkg/errors"
)

// DefaultPort is the server's default UDP port.
const DefaultPort = 27067

// DefaultInterfacePort is the loopback port the relay page reads the mods'
// interfaces from when its URL names none.
const DefaultInterfacePort = 4320

// DefaultRelay hosts the relay page the game reads the mods' interfaces
// through.
const DefaultRelay = "https://hyperline.gg"

// BridgePath is the relay page's path under its origin. The page reads the
// screen from the loopback port its query names as port, or from
// DefaultInterfacePort.
const BridgePath = "/app/relay/bridge.html"

// maxAnswers bounds the forwarded calls answered at once; later ones wait.
const maxAnswers = 8

// Session is a running play session: the host with the mods and, once the
// server is ready, the Deadlock client joined to it. A session without a game
// is the host alone.
type Session struct {
	// Executable is the modlock-host the session runs: MODLOCK_HOST, or the
	// downloaded release.
	Executable string
	// WithoutGame is true when the host runs no game.
	WithoutGame bool
	// control is the link to the host.
	control *Control
	// host is the host process.
	host *Host
	// served is the mods' interfaces and content in the player's game, or nil
	// without a game.
	served *Served
	// stopInterface unmounts the mods' interfaces and content from the
	// player's game and stops serving the interfaces; it runs once.
	stopInterface func()
	// stopOnDone ends the session when Start's context ends.
	stopOnDone func() bool
	// controlled is closed when the control link ends.
	controlled chan struct{}
	// released receives the host's answer to a release request.
	released chan struct{}
	// launched is set once the client launches or Stop begins, so the client
	// launches at most once and never for a stopping session.
	launched atomic.Bool
	// console is the connection to the launched client's console.
	console clientConsole
}

// Start starts the host with the mods and serves its control link. It
// returns an error marked ErrNoGame when this computer cannot run the game.
func Start(ctx context.Context, config Config) (*Session, error) {
	// Find the game and the host, or only the host that needs no game.
	var steam *Steam
	var gameDir string
	var account uint64
	find := FindNativeHost
	if !config.WithoutGame {
		var err error
		if steam, gameDir, err = findGame(); err != nil {
			return nil, err
		}
		account, find = steam.Account(), FindHost
	}
	executable, err := find(ctx, config.Version)
	if err != nil {
		return nil, err
	}

	// Listen for the host before it starts, so it can dial at once. The
	// local players are the mod's own developers, so give every human both
	// roles.
	link, err := NewControl()
	if err != nil {
		return nil, err
	}
	local := &players.RolesTable{Humans: []players.ModRole{players.ModRole_MOD_ROLE_DEVELOPER, players.ModRole_MOD_ROLE_TESTER}}
	if err := link.SetRoles(ctx, local); err != nil {
		_ = link.Close()
		return nil, err
	}

	// Mount the mods' interfaces and content before the host starts, so the
	// server loads the content too.
	screens := NewScreens(account)
	var served *Served
	stopInterface := func() {}
	if !config.WithoutGame {
		served = startInterface(config, gameDir, screens)
		stopInterface = sync.OnceFunc(served.Stop)
	}

	// Start the host. It outlives ctx until Stop has unmounted, since a game
	// joined to the server reloads its search paths when the server stops,
	// holding gameinfo.gi past any unmount that follows.
	host, err := StartHost(context.WithoutCancel(ctx), hostConfig(config, executable, gameDir, link.Address(), steam))
	if err != nil {
		stopInterface()
		_ = link.Close()
		return nil, err
	}

	// Stop the session when ctx ends, and pass the host's events on.
	session := &Session{Executable: executable, WithoutGame: config.WithoutGame, control: link, host: host, controlled: make(chan struct{}), released: make(chan struct{}, 1), served: served, stopInterface: stopInterface}
	session.stopOnDone = context.AfterFunc(ctx, session.Stop)
	handle := session.handler(ctx, config, steam, screens)

	// A host without a game reports its mods' ends as it exits, so its link
	// outlives ctx until then.
	linked := ctx
	if config.WithoutGame {
		linked = context.WithoutCancel(ctx)
	}
	go func() {
		defer close(session.controlled)
		_ = link.Run(linked, handle)
	}()
	return session, nil
}

// findGame finds a system that runs the host, Steam and the game, returning
// Steam and the game's directory, or an error marked ErrNoGame.
func findGame() (*Steam, string, error) {
	// Only Windows, or Linux through Proton, runs the host.
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		return nil, "", noGame(errors.New("Deadlock servers run on Windows, or on Linux through Proton"))
	}

	// Find Steam and the game it installed.
	steam, err := FindSteam()
	if err != nil {
		return nil, "", noGame(err)
	}
	gameDir, err := steam.Deadlock()
	if err != nil {
		return nil, "", noGame(err)
	}
	return steam, gameDir, nil
}

// startInterface serves the mods' content, and their interfaces when config
// names an address, to the game at gameDir from screens.
func startInterface(config Config, gameDir string, screens *Screens) *Served {
	// Read the mods' content; without it the game shows none.
	iface := Interface{GameDir: gameDir, Screen: screens.Screen, Events: config.Events}
	content, err := ReadContent(config.Mods)
	if err != nil {
		iface.fail(errors.Wrap(err, "the game shows no mod content"))
	}
	iface.Content = content

	// Serve the interfaces when the session names an address.
	if config.Interface != "" {
		iface.Address, iface.Relay, iface.Renderer = config.Interface, config.Relay, config.Renderer
	}
	return StartInterface(iface)
}

// hostConfig returns the host run of the session config, with the host's
// executable, the game's directory, the control link's address and Steam.
func hostConfig(config Config, executable, gameDir, control string, steam *Steam) HostConfig {
	return HostConfig{
		Executable:  executable,
		WithoutGame: config.WithoutGame,
		GameDir:     gameDir,
		Mods:        config.Mods,
		Control:     control,
		Port:        config.Port,
		Map:         config.Map,
		GameMode:    config.GameMode,
		Args:        config.Args,
		Settings:    config.Settings,
		Files:       config.Files,
		Fixtures:    config.Fixtures,
		Steam:       steam,
		Output:      config.HostOutput,
	}
}

// handler returns the handler of the host's events: it answers forwarded
// calls away from the events, and passes each other event on followed by the
// frame it changes, launching the client at the first ready server.
func (s *Session) handler(ctx context.Context, config Config, steam *Steam, screens *Screens) func(*control.HostEvent) {
	frame := NewFrame(config.Version, config.Mods)
	turns := make(chan struct{}, maxAnswers)
	return func(event *control.HostEvent) {
		// Answer a forwarded call away from the events, which go on.
		if call := event.GetServiceCall(); call != nil {
			go answer(ctx, s.control, config.Answer, turns, call)
			return
		}

		// Wake a Stop waiting for its players' release.
		if event.GetReleased() != nil {
			select {
			case s.released <- struct{}{}:
			default:
			}
		}

		// Follow the event, launching the client at the first ready server.
		framed := frame.Follow(event)
		screens.Handle(event)
		if event.GetReady() != nil && config.Launch && !config.WithoutGame && !s.launched.Swap(true) {
			if err := s.launchClient(ctx, config, steam); err != nil {
				event = failedEvent(err)
			}
		}

		// Pass the event on, then the frame it changed.
		config.Events(event)
		for _, update := range framed {
			screens.Handle(update)
			config.Events(update)
		}
	}
}

// answer ends one forwarded call with what fn answers, or with why it could
// not, waiting for a turn among the answers in progress.
func answer(ctx context.Context, link *Control, fn func(context.Context, *control.ServiceCall) ([]byte, error), turns chan struct{}, call *control.ServiceCall) {
	// Take a turn, then ask.
	ended := &control.ServiceAnswer{Id: call.GetId()}
	select {
	case turns <- struct{}{}:
		defer func() { <-turns }()
		if fn == nil {
			ended.Error = "this session forwards no services"
		} else if payload, err := fn(ctx, call); err != nil {
			ended.Error = cmp.Or(err.Error(), "the service failed")
		} else {
			ended.Payload = payload
		}
	case <-ctx.Done():
		ended.Error = "the session ended"
	}

	// Send the answer; a session that ended sends nothing.
	_ = link.Answer(ctx, ended)
}

// Reload asks the host to replace the running mod built at path, first
// adding the mod's changed content to the mounted package, so the reloaded
// mod finds the content its rebuilt addon names.
func (s *Session) Reload(ctx context.Context, path string) error {
	if s.served != nil {
		s.served.AddContent(path)
	}
	return s.control.Reload(ctx, path)
}

// Call asks the host to call a service a running mod serves; the answer
// arrives as a called event.
func (s *Session) Call(ctx context.Context, call *control.ModCall) error {
	return s.control.Call(ctx, call)
}

// Command asks the host to deliver line to the running mods as if the first
// connected human sent that console command from their game. A command no
// mod takes comes back as a CommandFailed event.
func (s *Session) Command(ctx context.Context, line string) error {
	return s.control.Command(ctx, line)
}

// Controllers passes one player's controller frames, which the caller bound
// to that player, to the host.
func (s *Session) Controllers(ctx context.Context, frames *controllers.ControllerFrames) error {
	return s.control.Controllers(ctx, frames)
}

// SetService installs a lobby's applied configuration before restarting its mod.
func (s *Session) SetService(ctx context.Context, reply *control.ServiceReply) error {
	return s.control.SetService(ctx, reply)
}

// Wait waits for the host to exit and its last events to arrive.
func (s *Session) Wait() error {
	// Wait for the host, then close the link, the interfaces it fed and the
	// client's console.
	err := s.host.Wait()
	s.stopOnDone()
	_ = s.control.Close()
	s.stopInterface()
	s.console.stop()
	<-s.controlled
	return err
}

// Stop unmounts the mods from the player's game, gives the game back the
// settings changed through its console, releases the players, then ends the
// host. The unmount comes first because the game, once it leaves
// the server, holds gameinfo.gi while it reloads its search paths; the
// running server and game keep the package they loaded. The release lets the
// server restore the console variables it changed on each player, which a
// client keeps after the server is gone; Stop waits for it at most
// releaseWait. A Ready event that arrives after Stop begins launches no
// client, which would join a server about to end. A host without a game does
// all of this itself when interrupted.
func (s *Session) Stop() {
	s.launched.Store(true)
	s.stopInterface()
	s.console.stop()
	if s.host.Interrupt() {
		return
	}
	s.release()
	s.host.Stop()
}

// releaseWait bounds how long Stop waits for the host to release its players.
const releaseWait = time.Second

// release asks the host to disconnect every human and waits for its answer,
// the control link's end or releaseWait, whichever comes first.
func (s *Session) release() {
	ctx, cancel := context.WithTimeout(context.Background(), releaseWait)
	defer cancel()
	if s.control.Release(ctx) != nil {
		return
	}
	select {
	case <-s.released:
	case <-s.controlled:
	case <-ctx.Done():
	}
}
