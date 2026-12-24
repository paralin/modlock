package session

import (
	"cmp"
	"context"
	"sync"
	"time"

	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/controllers"
	"github.com/paralin/modlock/src/wasm/players"
	"github.com/pkg/errors"
)

// maxAnswers bounds the forwarded calls answered at once; later ones wait.
const maxAnswers = 8

// releaseWait bounds how long Stop waits for the host to release its players.
const releaseWait = time.Second

// Session is a running play session: the host with the mods and, once the
// server is ready, the Deadlock client joined to it. Session.tla describes its
// states.
type Session struct {
	// Executable is the modlock-host.exe the session runs: MODLOCK_HOST, or
	// the downloaded release.
	Executable string
	// WithoutGame is true when the session runs mods in modlock-host with no
	// game.
	WithoutGame bool
	// control is the link to the host. It ends when the host does, and not
	// with Start's context, so Stop can still ask the host for something.
	control *Control
	// host is the host process.
	host *Host
	// served is the mods' interfaces and content in the player's game.
	served *Served
	// launch runs once: for the launch of the client at the first ready
	// server, or for Stop, after which no client launches.
	launch sync.Once
	// stop runs the steps of Stop once.
	stop sync.Once
	// stopOnDone keeps the end of Start's context from calling Stop.
	stopOnDone func() bool
	// controlled is closed when the control link ends.
	controlled chan struct{}
	// released receives the host's answer to a release request.
	released chan struct{}
	// console is the connection to the launched client's console.
	console clientConsole
}

// Start starts the host with the mods and serves its control link. It
// returns an error marked ErrNoGame when this computer cannot run the game.
// The session stops, as by Stop, when ctx ends.
func Start(ctx context.Context, config Config) (*Session, error) {
	// Find the game and the host, or only the native host without a game.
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
	if !config.WithoutGame {
		served = startInterface(config, gameDir, screens)
	}
	host, err := StartHost(ctx, hostConfig(config, executable, gameDir, link.Address(), steam))
	if err != nil {
		if served != nil {
			served.Stop()
		}
		_ = link.Close()
		return nil, err
	}

	// Pass the host's events on until it exits, and stop it when ctx ends.
	session := newSession(link, host, served)
	session.Executable = executable
	session.WithoutGame = config.WithoutGame
	handle := session.handler(ctx, config, steam, screens)
	go func() {
		defer close(session.controlled)
		_ = link.Run(context.WithoutCancel(ctx), handle)
	}()
	session.stopOnDone = context.AfterFunc(ctx, session.Stop)
	return session, nil
}

// newSession returns the session of host, which dials link, with the mods'
// interfaces and content in served.
func newSession(link *Control, host *Host, served *Served) *Session {
	return &Session{
		control:    link,
		host:       host,
		served:     served,
		controlled: make(chan struct{}),
		released:   make(chan struct{}, 1),
	}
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
		if event.GetReady() != nil && config.Launch && !config.WithoutGame {
			s.launch.Do(func() {
				if err := s.launchClient(ctx, config, steam); err != nil {
					event = failedEvent(err)
				}
			})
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
	if s.served != nil {
		s.served.Stop()
	}
	s.console.stop()
	<-s.controlled
	return err
}

// Stop unmounts the mods from the player's game, gives the game back the
// settings changed through its console, releases the players, then ends the
// host. The unmount comes first because the game, once it leaves the server,
// holds gameinfo.gi while it reloads its search paths; the running server and
// game keep the package they loaded. Restoring the client's console comes
// before the release so the server puts back the player's own values last.
// A Ready event that arrives after Stop begins launches no client, which would
// join a server about to end. A second call waits for the first.
func (s *Session) Stop() {
	s.stop.Do(func() {
		s.launch.Do(func() {})
		if s.WithoutGame {
			if s.host.Interrupt() {
				return
			}
			s.release()
			s.host.Stop()
			return
		}
		if s.served != nil {
			s.served.Stop()
		}
		s.console.stop()
		s.release()
		s.host.Stop()
	})
}

// release asks the host to disconnect every human and waits for its answer,
// the control link's end or releaseWait, whichever comes first. It closes the
// listener first, so the link of a host that has yet to connect, and has no
// players, ends at once.
func (s *Session) release() {
	// Ask the host.
	_ = s.control.Close()
	ctx, cancel := context.WithTimeout(context.Background(), releaseWait)
	defer cancel()
	if s.control.Release(ctx) != nil {
		return
	}

	// Wait for its answer.
	select {
	case <-s.released:
	case <-s.controlled:
	case <-ctx.Done():
	}
}
