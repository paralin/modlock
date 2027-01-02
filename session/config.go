package session

import (
	"context"

	"github.com/paralin/modlock/session/host"
	"github.com/paralin/modlock/session/mount"
	"github.com/paralin/modlock/source2/vconsole"
	"github.com/paralin/modlock/src/host_app/control"
)

// Config describes a play session.
type Config struct {
	// Version is the CLI release version whose host binary the session runs,
	// unless overridden by MODLOCK_HOST.
	Version string
	// WithoutGame runs the mods in modlock-host with no game, on its own frame
	// clock and with a stand-in player. Host.Port, Launch, Interface, Relay,
	// Renderer and Preflight are unused, since no game joins.
	WithoutGame bool
	// Host is how the host runs the mods.
	Host host.Config
	// Answer answers each started call of a service the fixtures forward,
	// returning the reply or the error that fails the call. A session whose
	// fixtures forward nothing needs none.
	Answer func(ctx context.Context, call *control.ServiceCall) ([]byte, error)
	// Launch starts the Deadlock client once the server is ready.
	Launch bool
	// VConsole launches the client with its developer console open to
	// Modlock. The client then runs insecure, so the player cannot join
	// matchmaking until they restart it.
	VConsole bool
	// VConsolePort is the TCP port of the client's console, or zero for a
	// free one.
	VConsolePort int
	// VConsoleReady receives the connection to the client's console once the
	// client runs commands, or why there is none. Stop closes the
	// connection. Nil reports neither.
	VConsoleReady func(console *vconsole.Session, err error)
	// Interface is the loopback address the player's game reads the mods'
	// interfaces from, or empty to serve none.
	Interface string
	// Relay is the origin of the https page the game reads them through.
	Relay string
	// Renderer is the built renderer, which the session mounts in the game so
	// it draws the interfaces, or nil to leave the game unchanged.
	Renderer *mount.Renderer
	// Preflight runs before the session mounts its package in the game, with
	// the installation directory, when the session has a game. It reports
	// what it finds and never blocks the session.
	Preflight func(gameDir string)
	// Events receives each host event, on one goroutine.
	Events func(*control.HostEvent)
}
