// Package adoption follows the configurations the store offers a hosted lobby
// and what the local host made of each, across the sockets that carry them.
// LobbyApplication.tla models which offers restart the game, and Adoption.tla
// the results repeated after a dropped socket.
package adoption

import (
	"context"
	"time"

	"github.com/aperturerobotics/go-websocket"
	"github.com/paralin/modlock/src/host_app/control"
)

// writeTimeout bounds sending one result, so a dead connection cannot hold up
// the end of a session.
const writeTimeout = 10 * time.Second

// Application follows configurations offered to one local host across socket
// reconnects. A failed Apply keeps its last successful configuration. The
// zero value has seen no offer. One goroutine at a time uses it.
type Application struct {
	// offered is the most recent configuration the store sent.
	offered *control.ServiceReply
	// confirmed is the configuration the local host last adopted successfully.
	confirmed string
	// result repeats the last adoption result after a dropped socket.
	result *control.ServiceResult
}

// Offer reports whether next needs to restart the mod. The store may repeat
// the successful configuration after a later Apply failed; it is already running.
func (a *Application) Offer(next *control.ServiceReply) bool {
	if next == nil || next.EqualVT(a.offered) {
		return false
	}
	a.offered = next
	return next.GetId() != a.confirmed
}

// adopt records the host's result without losing its last successful identity.
func (a *Application) adopt(result *control.ServiceResult) {
	a.result = result
	if result.GetError() == "" {
		a.confirmed = result.GetId()
	}
}

// Send retains result before writing it so reconnect can retry a failed write.
func (a *Application) Send(ctx context.Context, conn *websocket.Conn, result *control.ServiceResult) error {
	a.adopt(result)
	return write(ctx, conn, result)
}

// Replay writes the last adoption result, if one exists, without changing it.
func (a *Application) Replay(ctx context.Context, conn *websocket.Conn) error {
	if a.result == nil {
		return nil
	}
	return write(ctx, conn, a.result)
}

// write sends one generated result as the existing binary message. The socket
// drops without a close if a write's context ends, which tells the store only
// that the host is gone. So the write outlives ctx, and its caller closes the
// socket normally once ctx has ended.
func write(ctx context.Context, conn *websocket.Conn, result *control.ServiceResult) error {
	// Encode the result, then write it on a context of its own.
	data, err := result.MarshalVT()
	if err != nil {
		return err
	}
	sending, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	return conn.Write(sending, websocket.MessageBinary, data)
}
