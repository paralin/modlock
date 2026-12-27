// Package hostcall turns the functions that answer a mod's host calls into
// handlers of the encoded calls.
package hostcall

import (
	"math"

	"github.com/paralin/modlock/src/geometry"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// Message is a protobuf message with fast encoding.
type Message interface {
	// MarshalVT encodes the message.
	MarshalVT() ([]byte, error)
	// UnmarshalVT decodes data into the message.
	UnmarshalVT(data []byte) error
}

// Handler answers the calls of one method from state.
type Handler[S any] func(state S, call *wasm.Call) *wasm.Reply

// Handle returns a Handler that decodes each call's request for answer and
// encodes its response, which is nil for a method that answers nothing. An
// error, or a request that does not decode, fails the call.
func Handle[S, M any, P interface {
	*M
	Message
}](answer func(state S, request P) (Message, error)) Handler[S] {
	return func(state S, call *wasm.Call) *wasm.Reply {
		// Decode the request and answer it.
		var response Message
		request := P(new(M))
		err := request.UnmarshalVT(call.GetRequest())
		if err != nil {
			err = errors.New("the " + call.GetMethod() + " request is malformed")
		} else {
			response, err = answer(state, request)
		}

		// Encode the response or the error.
		if err != nil {
			return &wasm.Reply{Error: err.Error()}
		}
		if response == nil {
			return &wasm.Reply{}
		}
		data, err := response.MarshalVT()
		if err != nil {
			return &wasm.Reply{Error: err.Error()}
		}
		return &wasm.Reply{Response: data}
	}
}

// Vec3 copies a request's vector, reading an omitted one as the origin.
func Vec3(v *geometry.Vec3) *geometry.Vec3 {
	return &geometry.Vec3{X: v.GetX(), Y: v.GetY(), Z: v.GetZ()}
}

// Angles copies a request's angles, reading omitted ones as facing ahead.
func Angles(a *geometry.EulerAngles) *geometry.EulerAngles {
	return &geometry.EulerAngles{Pitch: a.GetPitch(), Yaw: a.GetYaw(), Roll: a.GetRoll()}
}

// Finite reports whether the host would place something at position, facing
// angles. The host keeps both in float32, so a number past float32's range is
// not finite there either. An omitted part is finite.
func Finite(position *geometry.Vec3, angles *geometry.EulerAngles) bool {
	for _, v := range []float64{
		position.GetX(), position.GetY(), position.GetZ(),
		angles.GetPitch(), angles.GetYaw(), angles.GetRoll(),
	} {
		if placed := float64(float32(v)); math.IsNaN(placed) || math.IsInf(placed, 0) {
			return false
		}
	}
	return true
}
