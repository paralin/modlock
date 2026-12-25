package mod

import (
	"errors"
	"fmt"

	"github.com/paralin/modlock/src/wasm"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// message is a protobuf message with fast encoding.
type message interface {
	// MarshalVT returns the message's encoding.
	MarshalVT() ([]byte, error)
	// UnmarshalVT reads an encoding into the message.
	UnmarshalVT([]byte) error
}

// Log writes one line to the server log under the mod's name. Arguments are
// formatted as by fmt.Sprint.
func Log(args ...any) {
	_ = logLine(fmt.Sprint(args...))
}

// exchange sends the host one encoded call and returns its encoded reply; a
// test replaces it to answer the calls itself.
var exchange = hostExchange

// invoke calls one Host method with request and decodes its answer into
// response, which is nil for a method that answers nothing.
func invoke(method string, request, response message) error {
	// Encode the call for the host boundary.
	data, err := request.MarshalVT()
	if err != nil {
		return err
	}
	data, err = (&wasm.Call{Method: method, Request: data}).MarshalVT()
	if err != nil {
		return err
	}

	// Exchange the call for the host's reply.
	data, err = exchange(data)
	if err != nil {
		return err
	}
	reply := &wasm.Reply{}
	if err := reply.UnmarshalVT(data); err != nil {
		return err
	}

	// Report the host's error or decode its response.
	if message := reply.GetError(); message != "" {
		return errors.New(message)
	}
	if response == nil {
		return nil
	}
	return response.UnmarshalVT(reply.GetResponse())
}

// noEntity is what the host reads for a handle that names no entity.
const noEntity = 0xffffffff

// fieldRead returns value, read as kind, or nil for a handle that names no
// entity.
func fieldRead(kind FieldType, value any) any {
	if kind == FieldTypeHandle && value == any(float64(noEntity)) {
		return nil
	}
	return value
}

// answer returns the reply carrying a handler's response or error. A nil
// response answers nothing.
func answer(response message, err error) *wasm.Reply {
	// Report an error, or that there is nothing to answer.
	if err != nil {
		return &wasm.Reply{Error: err.Error()}
	}
	if response == nil {
		return &wasm.Reply{}
	}

	// Encode the response.
	data, err := response.MarshalVT()
	if err != nil {
		return &wasm.Reply{Error: err.Error()}
	}
	return &wasm.Reply{Response: data}
}

// ApplyUi sends one change to the interface the player sees. Package ui builds
// the changes; a mod draws with ui.Show rather than calling this.
func ApplyUi(p Player, change *uipb.Change) error {
	return invoke("Ui", &uipb.UiRequest{Player: p.Slot(), Change: change}, nil)
}
