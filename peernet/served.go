package peernet

import (
	"context"

	"github.com/aperturerobotics/controllerbus/controller"
	"github.com/pkg/errors"
	"github.com/s4wave/spacewave/net/link"
	"github.com/s4wave/spacewave/net/stream"
)

// served is the part every bus controller here shares: it names itself and
// has no work of its own, since it only answers directives.
type served struct {
	// name is the controller's identifier under modlock/peernet.
	name string
	// description says what the controller serves.
	description string
}

// GetControllerInfo identifies the controller.
func (s served) GetControllerInfo() *controller.Info {
	return controller.NewInfo("modlock/peernet/"+s.name, controller.MustParseVersion("0.0.1"), s.description)
}

// Execute does nothing; directives arrive on their own.
func (s served) Execute(context.Context) error { return nil }

// Close does nothing; each stream ends with its own context.
func (s served) Close() error { return nil }

// messagesOf returns mounted's message stream, or closes a stream that carries
// no messages.
func messagesOf(mounted link.MountedStream) (stream.MessageStream, error) {
	messages, ok := mounted.GetStream().(stream.MessageStream)
	if !ok {
		mounted.GetStream().Close()
		return nil, errors.New("the stream carries no messages")
	}
	return messages, nil
}
