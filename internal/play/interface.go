package play

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strconv"

	"github.com/paralin/modlock/js"
	"github.com/paralin/modlock/session"
)

// Interface says how a game reads the mods' interfaces.
type Interface struct {
	// Port is the loopback port the game reads them from, or zero for none.
	Port uint16
	// Relay is the origin of the https page it reads them through.
	Relay string
}

// readRenderer reads the built renderer the game draws the mods' interfaces
// with from the installed library.
func readRenderer(ctx context.Context) (*session.Renderer, error) {
	// Find the library.
	library, err := js.Library(ctx)
	if err != nil {
		return nil, err
	}

	// Read the renderer and its layouts.
	script, err := os.ReadFile(filepath.Join(library, js.Renderer))
	if err != nil {
		return nil, err
	}
	layout, err := os.ReadFile(filepath.Join(library, js.LayoutLibrary))
	if err != nil {
		return nil, err
	}
	return &session.Renderer{Script: script, Layout: layout}, nil
}

// loopback is the address of port on this computer.
func loopback(port int) string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

// Listen listens on a loopback port, or on a free one when another program
// holds it.
func Listen(port int) (net.Listener, error) {
	listener, err := net.Listen("tcp", loopback(port))
	if err != nil {
		listener, err = net.Listen("tcp", loopback(0))
	}
	return listener, err
}
