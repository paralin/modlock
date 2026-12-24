package play

import (
	"context"

	modcli "github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/controllers"
	"github.com/paralin/modlock/session"
	pb "github.com/paralin/modlock/src/wasm/controllers"
)

// localControllers feeds this PC's controllers to its own player. The sandbox
// has no game connections, so it gets no feed.
type localControllers struct {
	// hub binds the session's players from its events.
	hub *controllers.Hub
	// queued holds the frames on their way to the server. The hub sends under
	// its lock, so another goroutine hands them over.
	queued chan *pb.ControllerFrames
	// done is closed once nothing hands the frames over.
	done chan struct{}
}

// followControllers returns the controllers of the player on this PC in the
// session out reports. Call it before the session starts, so its hub sees each
// join. They are read once feed runs, until ctx ends.
func followControllers(ctx context.Context, out *output.Printer) *localControllers {
	// Queue the frames for feed, unless nothing takes them any more.
	queued := make(chan *pb.ControllerFrames, 16)
	done := make(chan struct{})
	hub := controllers.NewHub(func(frames *pb.ControllerFrames) {
		select {
		case queued <- frames:
		case <-done:
		case <-ctx.Done():
		}
	})

	// Bind the players as they come and go.
	out.Tap(func(event *modcli.Event) {
		if host := event.GetHost(); host != nil {
			hub.Follow(host)
		}
	})
	return &localControllers{hub, queued, done}
}

// feed reads the devices while the mods of game watch them, and hands their
// frames to its server, until ctx ends or the server is gone.
func (l *localControllers) feed(ctx context.Context, game *session.Session) {
	// Stop reading once the server takes no more.
	defer close(l.done)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go controllers.FeedLocal(ctx, l.hub, nil)
	for {
		select {
		case frames := <-l.queued:
			if game.Controllers(ctx, frames) != nil {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}
