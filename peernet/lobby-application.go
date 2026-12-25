package peernet

import (
	"context"
	"time"

	"github.com/aperturerobotics/go-websocket"
	"github.com/paralin/modlock/src/host_app/control"
)

// lobbyApplication follows configurations offered to one local host across
// socket reconnects. A failed Apply keeps its last successful configuration.
type lobbyApplication struct {
	// offered is the most recent configuration the store sent.
	offered *control.ServiceReply
	// confirmed is the configuration the local host last adopted successfully.
	confirmed string
	// result repeats the last adoption result after a dropped socket.
	result *control.ServiceResult
}

// offer reports whether next needs to restart the mod. The store may repeat
// the successful configuration after a later Apply failed; it is already running.
func (a *lobbyApplication) offer(next *control.ServiceReply) bool {
	if next == nil || next.EqualVT(a.offered) {
		return false
	}
	a.offered = next
	return next.GetId() != a.confirmed
}

// adopt records the host's result without losing its last successful identity.
func (a *lobbyApplication) adopt(result *control.ServiceResult) {
	a.result = result
	if result.GetError() == "" {
		a.confirmed = result.GetId()
	}
}

// send retains result before writing it so reconnect can retry a failed write.
func (a *lobbyApplication) send(ctx context.Context, conn *websocket.Conn, result *control.ServiceResult) error {
	a.adopt(result)
	return writeLobbyResult(ctx, conn, result)
}

// replay writes the last adoption result, if one exists, without changing it.
func (a *lobbyApplication) replay(ctx context.Context, conn *websocket.Conn) error {
	if a.result == nil {
		return nil
	}
	return writeLobbyResult(ctx, conn, a.result)
}

// lobbyWriteTimeout bounds sending one result, so a dead connection cannot
// hold up the end of a session.
const lobbyWriteTimeout = 10 * time.Second

// writeLobbyResult sends one generated result as the existing binary message.
// The socket drops without a close if a write's context ends, so the write
// outlives ctx and its caller closes the socket normally once ctx has ended.
func writeLobbyResult(ctx context.Context, conn *websocket.Conn, result *control.ServiceResult) error {
	data, err := result.MarshalVT()
	if err != nil {
		return err
	}
	sending, cancel := context.WithTimeout(context.WithoutCancel(ctx), lobbyWriteTimeout)
	defer cancel()
	return conn.Write(sending, websocket.MessageBinary, data)
}
