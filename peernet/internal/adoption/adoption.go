// Package adoption follows the configurations the store offers a hosted lobby
// and what the local host made of each, across the sockets that carry them.
// LobbyApplication.tla models which offers restart the game, and Adoption.tla
// the results repeated after a dropped socket.
package adoption

import (
	"context"

	"github.com/aperturerobotics/go-websocket"
	"github.com/paralin/modlock/src/host_app/control"
)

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

// write sends one generated result as the existing binary message.
func write(ctx context.Context, conn *websocket.Conn, result *control.ServiceResult) error {
	data, err := result.MarshalVT()
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageBinary, data)
}
