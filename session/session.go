package session

import (
	"cmp"
	"context"
	"sync"
	"time"

	"github.com/paralin/modlock/session/host"
	"github.com/paralin/modlock/session/internal/console"
	"github.com/paralin/modlock/source2/vconsole"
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
	host process
	// served is the mods' interfaces and content in the player's game, or nil
	// without a game.
	served *Served
	// controlled is closed when the control link ends.
	controlled chan struct{}
	// released receives the host's answer to a release request.
	released chan struct{}
	// stopOnDone keeps Start's context from stopping the session.
	stopOnDone func() bool
	// stop is Stop's work, which runs once.
	stop sync.Once

	// mu guards the fields below. It is held while the client launches, so a
	// session that is ending either sees the launch whole or prevents it.
	mu sync.Mutex
	// phase is how far the session has come.
	phase phase
	// console is the connection to the launched client's console, or nil
	// without one.
	console *console.Console
}

// phase is how far a session has come. It only moves forward, so a session
// launches its client at most once, and never once it is ending.
type phase int

const (
	// starting is a session whose server has not been ready yet.
	starting phase = iota
	// playing is a session whose server was ready, so its client launched if
	// the session launches one.
	playing
	// ending is a session that Stop or the host's exit is taking down.
	ending
)

// process is a running modlock-host.
type process interface {
	// Wait waits for the host to exit.
	Wait() error
	// Interrupt asks a host that runs no game to stop its mods and exit, and
	// reports whether it was asked.
	Interrupt() bool
	// Stop ends the host.
	Stop()
}

// Start starts the host with the mods and serves its control link. It
// returns an error marked ErrNoGame when this computer cannot run the game.
func Start(ctx context.Context, config Config) (*Session, error) {
	// Find what the session runs, and listen for the host before it starts, so
	// it can dial at once.
	executable, steam, game, err := findHost(ctx, config)
	if err != nil {
		return nil, err
	}
	link, err := listen(ctx)
	if err != nil {
		return nil, err
	}

	// Mount the mods' interfaces and content before the host starts, so the
	// server loads the content too.
	screens := NewScreens(0)
	var served *Served
	if game != nil {
		if config.Preflight != nil {
			config.Preflight(game.Dir)
		}
		screens = NewScreens(steam.Account())
		served = startInterface(config, game.Dir, screens)
	}

	// Start the host. It outlives ctx until Stop has unmounted, since a game
	// joined to the server reloads its search paths when the server stops,
	// holding gameinfo.gi past any unmount that follows.
	running, err := host.Start(executable, link.Address(), config.Host, game)
	if err != nil {
		served.Stop()
		_ = link.Close()
		return nil, err
	}

	// Stop the session when ctx ends, and pass the host's events on.
	session := &Session{
		Executable:  executable,
		WithoutGame: config.WithoutGame,
		control:     link,
		host:        running,
		served:      served,
		controlled:  make(chan struct{}),
		released:    make(chan struct{}, 1),
	}
	session.stopOnDone = context.AfterFunc(ctx, session.Stop)
	go session.follow(ctx, session.handler(ctx, config, steam, screens))
	return session, nil
}

// findHost finds the modlock-host that runs config, and Steam and the game,
// which are nil for a session without a game.
func findHost(ctx context.Context, config Config) (string, *Steam, *host.Game, error) {
	// Without a game, only the host is needed, built for this system.
	if config.WithoutGame {
		executable, err := host.FindNative(ctx, config.Version)
		return executable, nil, nil, err
	}

	// Find the game first, since a computer without one needs no host.
	steam, game, err := findGame()
	if err != nil {
		return "", nil, nil, err
	}
	executable, err := host.Find(ctx, config.Version)
	return executable, steam, game, err
}

// listen opens the control link the host dials. The local players are the
// mods' own developers, so the link gives every human both roles.
func listen(ctx context.Context) (*Control, error) {
	// Open the link.
	link, err := NewControl()
	if err != nil {
		return nil, err
	}

	// Queue the roles, which the host takes once it dials.
	local := &players.RolesTable{Humans: []players.ModRole{players.ModRole_MOD_ROLE_DEVELOPER, players.ModRole_MOD_ROLE_TESTER}}
	if err := link.SetRoles(ctx, local); err != nil {
		_ = link.Close()
		return nil, err
	}
	return link, nil
}

// follow passes the host's events to handle until the control link ends. A host
// without a game reports its mods' ends as it exits, so its link outlives ctx
// until then.
func (s *Session) follow(ctx context.Context, handle func(*control.HostEvent)) {
	defer close(s.controlled)
	if s.WithoutGame {
		ctx = context.WithoutCancel(ctx)
	}
	_ = s.control.Run(ctx, handle)
}

// startInterface serves the mods' content, and their interfaces when config
// names an address, to the game at gameDir from screens.
func startInterface(config Config, gameDir string, screens *Screens) *Served {
	// Read the mods' content; without it the game shows none.
	iface := Interface{GameDir: gameDir, Screen: screens.Screen, Events: config.Events}
	content, err := ReadContent(config.Host.Mods)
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
	frame := NewFrame(config.Version, config.Host.Mods)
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
		if event.GetReady() != nil {
			if err := s.play(ctx, config, steam); err != nil {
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

// maxAnswers bounds the forwarded calls answered at once; later ones wait.
const maxAnswers = 8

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

// play launches the Deadlock client through starter, and connects to its
// console when config asks for it, at the session's first ready server. Later
// ones, a session that is ending and one that launches no client do nothing.
func (s *Session) play(ctx context.Context, config Config, starter vconsole.Starter) error {
	// Take the session's one launch.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.phase != starting {
		return nil
	}
	s.phase = playing
	if !config.Launch || config.WithoutGame {
		return nil
	}

	// Launch the client into the server.
	options, port, err := clientOptions(config)
	if err != nil {
		return err
	}
	if err := starter.LaunchDeadlock(ctx, options...); err != nil {
		return errors.Wrap(err, "launch Deadlock")
	}
	if port != 0 {
		s.console = console.Connect(vconsole.LocalAddress(port), config.VConsoleReady)
	}
	return nil
}

// Reload asks the host to replace the running mod built at path, first
// adding the mod's changed content to the mounted package, so the reloaded
// mod finds the content its rebuilt addon names.
func (s *Session) Reload(ctx context.Context, path string) error {
	s.served.AddContent(path)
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
	// Wait for the host, then close the link and take the session down as
	// Stop does.
	err := s.host.Wait()
	s.stopOnDone()
	_ = s.control.Close()
	s.end()
	<-s.controlled
	return err
}

// Stop unmounts the mods from the player's game, gives the game back the
// settings changed through its console, releases the players, then ends the
// host. The unmount comes first because the game, once it leaves the server,
// holds gameinfo.gi while it reloads its search paths; the running server and
// game keep the package they loaded. The release lets the server restore the
// console variables it changed on each player, which a client keeps after the
// server is gone; Stop waits for it at most releaseWait. A host without a game
// does all of this itself when interrupted. A later call returns once the
// first has finished.
func (s *Session) Stop() {
	s.stop.Do(func() {
		s.end()
		if s.host.Interrupt() {
			return
		}
		s.release()
		s.host.Stop()
	})
}

// end keeps a Ready event still to come from launching the client, which would
// join a server that is gone, and gives the player's game back: it unmounts
// the mods, then restores the settings changed through the game's console.
// Stop and Wait both call it, and each returns once that is done.
func (s *Session) end() {
	// Launch nothing from here on.
	s.mu.Lock()
	s.phase = ending
	client := s.console
	s.mu.Unlock()

	// Give the game back.
	s.served.Stop()
	client.Stop()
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
