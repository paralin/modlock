// Package localpeer finds which user of this computer opened a loopback
// connection. Every program on the computer can reach a loopback port, so a
// listener that serves only its own user's programs asks the system about each
// connection before it reads or writes a byte.
package localpeer

import (
	"net"
	"net/netip"

	"github.com/pkg/errors"
)

var (
	// ErrOtherUser reports that another user's program opened the connection,
	// or one that runs with rights this program lacks.
	ErrOtherUser = errors.New("another user of this computer, or a program with higher rights, opened it")
	// ErrUnlisted reports that the system lists no socket for the peer, as
	// when it has disconnected, so nothing says whose it was.
	ErrUnlisted = errors.New("the system does not say who opened it")
)

// CheckUser returns nil when a program of this user opened conn, a TCP
// connection a listener on 127.0.0.1 accepted, and otherwise why it cannot say
// so. It reads the system's table of sockets once, and once more when the first
// read lists no such socket, since a read can miss a row while other sockets
// close.
func CheckUser(conn net.Conn) error {
	peer, err := netip.ParseAddrPort(conn.RemoteAddr().String())
	if err != nil {
		return errors.Wrap(err, "read the peer's address")
	}
	own, err := netip.ParseAddrPort(conn.LocalAddr().String())
	if err != nil {
		return errors.Wrap(err, "read the connection's address")
	}
	if err := checkUser(peer, own); !errors.Is(err, ErrUnlisted) {
		return err
	}
	return checkUser(peer, own)
}
