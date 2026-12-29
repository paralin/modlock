// Package session runs a play session: modlock-host with the mods, a Deadlock
// client that joins it, and the control link that reports the mods' progress
// and reloads them.
package session

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"net"

	"github.com/paralin/modlock/session/internal/localpeer"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm/controllers"
	"github.com/paralin/modlock/src/wasm/players"
	"github.com/pkg/errors"
)

const (
	// maxMessage bounds one framed message from the host.
	maxMessage = 10_000_000
	// frameHeader is the size of the length that frames each message.
	frameHeader = 4
	// queuedRequests is how many requests wait for the host to connect
	// before the next one blocks.
	queuedRequests = 16
)

// Control is the controller's end of the control link. It listens on a
// loopback port and modlock-host dials it with --control; then the host
// streams its events and takes reloads and the players' roles, each message
// framed by its length as control.proto describes. Every program on the
// computer can reach the port, so the link serves only a program of the user
// that listens.
type Control struct {
	// listener accepts the host's connection.
	listener net.Listener
	// check returns why a connection is refused, or nil when a program of
	// this user opened it.
	check func(net.Conn) error
	// requests carries requests to the host once it connects.
	requests chan *control.ControlRequest
}

// NewControl listens on a free loopback port.
func NewControl() (*Control, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, errors.Wrap(err, "listen for the host")
	}
	return &Control{
		listener: listener,
		check:    localpeer.CheckUser,
		requests: make(chan *control.ControlRequest, queuedRequests),
	}, nil
}

// Address returns the address to pass to modlock-host --control.
func (c *Control) Address() string {
	return c.listener.Addr().String()
}

// Reload asks the host to replace the running mod named by the build at path.
// Requests made before the host connects wait for it.
func (c *Control) Reload(ctx context.Context, path string) error {
	return c.request(ctx, &control.ControlRequest{
		Body: &control.ControlRequest_Reload{Reload: &control.ReloadRequest{Path: path}},
	})
}

// SetService installs a service answer and restarts its mod with that answer.
func (c *Control) SetService(ctx context.Context, reply *control.ServiceReply) error {
	return c.request(ctx, &control.ControlRequest{Body: &control.ControlRequest_Service{Service: reply}})
}

// Answer ends one service call the host forwarded.
func (c *Control) Answer(ctx context.Context, answer *control.ServiceAnswer) error {
	return c.request(ctx, &control.ControlRequest{Body: &control.ControlRequest_Answer{Answer: answer}})
}

// SetRoles replaces the players' roles, which the mods read on each
// connection. Requests made before the host connects wait for it.
func (c *Control) SetRoles(ctx context.Context, roles *players.RolesTable) error {
	return c.request(ctx, &control.ControlRequest{
		Body: &control.ControlRequest_Roles{Roles: roles},
	})
}

// Controllers passes the frames of one player's controller stream, or its
// end, to the host, which keeps the latest state for the mods watching them.
func (c *Control) Controllers(ctx context.Context, frames *controllers.ControllerFrames) error {
	return c.request(ctx, &control.ControlRequest{Body: &control.ControlRequest_Controllers{Controllers: frames}})
}

// Call asks the host to call one method of a service a running mod serves.
// The host answers with a called event that carries the call's id.
func (c *Control) Call(ctx context.Context, call *control.ModCall) error {
	return c.request(ctx, &control.ControlRequest{Body: &control.ControlRequest_Call{Call: call}})
}

// Command asks the host to deliver line to the running mods as if the first
// connected human sent that console command from their game. A command no
// mod takes comes back as a CommandFailed event.
func (c *Control) Command(ctx context.Context, line string) error {
	return c.request(ctx, &control.ControlRequest{Body: &control.ControlRequest_Command{Command: line}})
}

// Release asks the host to disconnect every human, which restores the
// console variables the server changed on each of them. The host answers
// with a released event.
func (c *Control) Release(ctx context.Context) error {
	return c.request(ctx, &control.ControlRequest{Body: &control.ControlRequest_Release{Release: &control.ReleasePlayers{}}})
}

// request queues request for the call.
func (c *Control) request(ctx context.Context, request *control.ControlRequest) error {
	select {
	case c.requests <- request:
		return nil
	case <-ctx.Done():
		return context.Canceled
	}
}

// Run accepts the host's connection and passes each host event to handle
// until the host disconnects or ctx ends. It returns nil when the host
// disconnects. A program of another user that connects first is closed unread,
// and handle receives a failure event that says so.
func (c *Control) Run(ctx context.Context, handle func(*control.HostEvent)) error {
	// Accept one host; closing the listener ends the wait with ctx.
	stop := context.AfterFunc(ctx, func() { _ = c.listener.Close() })
	defer stop()
	conn, err := c.accept(handle)
	if err != nil {
		if ctx.Err() != nil {
			return context.Canceled
		}
		return errors.Wrap(err, "accept the host")
	}
	defer conn.Close()

	// Forward requests while the host is connected.
	sendCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go c.send(sendCtx, conn)

	// Pass events until the host disconnects.
	stopRead := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopRead()
	reader := bufio.NewReader(conn)
	for {
		event := &control.HostEvent{}
		if err := readMessage(reader, event); err != nil {
			if ctx.Err() != nil {
				return context.Canceled
			}
			return nil
		}

		// UI lifetimes and runs belong to the screen owner, not the mod that
		// filled the native request. Peer snapshots enter through another path.
		if change := event.GetUi().GetChange(); change != nil {
			change.Generation, change.Run = 0, 0
		}
		handle(event)
	}
}

// accept returns the first connection the check passes, closing those before
// it. It reports the first refusal to handle, since a host refused in error
// would otherwise look like one that never started.
func (c *Control) accept(handle func(*control.HostEvent)) (net.Conn, error) {
	reported := false
	for {
		// Take the next connection.
		conn, err := c.listener.Accept()
		if err != nil {
			return nil, err
		}
		refusal := c.check(conn)
		if refusal == nil {
			return conn, nil
		}

		// Close one the link does not serve.
		_ = conn.Close()
		if !reported {
			reported = true
			handle(failedEvent(errors.Wrap(refusal, "refused a connection to the control link")))
		}
	}
}

// send writes requests to conn until ctx ends or a write fails, framing
// each one in a buffer it reuses.
func (c *Control) send(ctx context.Context, conn net.Conn) {
	var frame []byte
	for {
		select {
		case <-ctx.Done():
			return
		case request := <-c.requests:
			data, err := request.MarshalVT()
			if err != nil {
				continue
			}
			frame = binary.LittleEndian.AppendUint32(frame[:0], uint32(len(data)))
			frame = append(frame, data...)
			if _, err := conn.Write(frame); err != nil {
				return
			}
		}
	}
}

// readMessage reads one framed message into message.
func readMessage(reader io.Reader, message interface{ UnmarshalVT([]byte) error }) error {
	// Bound the payload before allocating its frame.
	var header [frameHeader]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return err
	}
	size := binary.LittleEndian.Uint32(header[:])
	if size > maxMessage {
		return errors.Errorf("the host sent a %d byte message", size)
	}

	// Decode the complete frame, without consuming the following message.
	data := make([]byte, size)
	if _, err := io.ReadFull(reader, data); err != nil {
		return err
	}
	return message.UnmarshalVT(data)
}

// Close stops listening for the host.
func (c *Control) Close() error {
	return c.listener.Close()
}
