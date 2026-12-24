package session

import (
	"context"
	"io"

	"github.com/paralin/modlock/source2/vconsole"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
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

// Config describes a play session.
type Config struct {
	// Version is the CLI release version whose host binary the session runs,
	// unless overridden by MODLOCK_HOST.
	Version string
	// WithoutGame runs the mods in modlock-host with no game, on its own frame
	// clock and with a stand-in player. Port, Launch, Interface, Relay and
	// Renderer are unused, since no game joins.
	WithoutGame bool
	// Mods lists the built mods to load.
	Mods []string
	// Port is the server's UDP port.
	Port uint16
	// Map is the map the server starts, or empty for the default.
	Map string
	// GameMode is the game mode the server loads its maps in.
	GameMode wasm.Manifest_GameMode
	// Args are passed to each mod's start handlers.
	Args []string
	// Settings is the file path for persistent player settings, or empty for
	// session-only settings.
	Settings string
	// Files is the directory for persistent mod file writes, or empty to
	// disallow writes.
	Files string
	// Fixtures is the file of service fixtures the host answers from, a
	// control.Fixtures message, or empty for none.
	Fixtures string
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
	// HostOutput receives the host's console output.
	HostOutput io.Writer
	// Interface is the loopback address the player's game reads the mods'
	// interfaces from, or empty to serve none.
	Interface string
	// Relay is the origin of the https page the game reads them through.
	Relay string
	// Renderer is the built renderer, which the session mounts in the game so
	// it draws the interfaces, or nil to leave the game unchanged.
	Renderer *Renderer
	// Events receives each host event, on one goroutine.
	Events func(*control.HostEvent)
}
