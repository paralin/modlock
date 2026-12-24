package schema

import (
	"github.com/aperturerobotics/protobuf-go-lite/encoding/protowire"
	"github.com/pkg/errors"
)

// The numbers of the options src/wasm/sdk/sdk.proto declares. Each extends the
// options of one kind of declaration, so two may share a number.
const (
	optionProp    = 51001
	optionInput   = 51002
	optionRoot    = 51003
	optionReport  = 51004
	optionAnswer  = 51005
	optionTable   = 51001
	optionElement = 51001
	optionRule    = 51002
	optionToken   = 51003
	optionRefusal = 51004
	optionCall    = 51001
	optionEvent   = 51002
)

// options is the options message of any declaration. The descriptor package
// keeps an extension it does not know, so encoding the options returns it.
type options interface {
	// MarshalVT encodes the options, unknown extensions included.
	MarshalVT() ([]byte, error)
}

// decoded is a pointer to the message T an option holds.
type decoded[T any] interface {
	*T
	// UnmarshalVT decodes the option's bytes into the message.
	UnmarshalVT([]byte) error
}

// option returns the option number of from, or nil when from does not set it.
func option[T any, P decoded[T]](from options, number protowire.Number) (P, error) {
	// Join every occurrence, since protoc writes one for each part of an option
	// a declaration sets piece by piece.
	values, err := extension(from, number, protowire.BytesType)
	if err != nil || values == nil {
		return nil, err
	}
	var data []byte
	for _, value := range values {
		message, n := protowire.ConsumeBytes(value)
		if n < 0 {
			return nil, errors.Wrapf(protowire.ParseError(n), "option %d", number)
		}
		data = append(data, message...)
	}

	// Decode the message.
	message := P(new(T))
	return message, errors.Wrapf(message.UnmarshalVT(data), "option %d", number)
}

// optionNumber returns the enum option number of from, or zero when from does
// not set it.
func optionNumber(from options, number protowire.Number) (int32, error) {
	// Take the last value, as protobuf does for a field set twice.
	values, err := extension(from, number, protowire.VarintType)
	if err != nil || values == nil {
		return 0, err
	}
	value, n := protowire.ConsumeVarint(values[len(values)-1])
	if n < 0 {
		return 0, errors.Wrapf(protowire.ParseError(n), "option %d", number)
	}
	return int32(value), nil
}

// extension returns the encoded values of the field number of from, in order.
func extension(from options, number protowire.Number, want protowire.Type) ([][]byte, error) {
	// Encode the options, whose unknown fields come back as they arrived.
	data, err := from.MarshalVT()
	if err != nil {
		return nil, err
	}

	// Walk the fields.
	var values [][]byte
	for len(data) != 0 {
		// Read the field's tag and find its end.
		field, wire, n := protowire.ConsumeTag(data)
		if n < 0 {
			return nil, protowire.ParseError(n)
		}
		data = data[n:]
		if n = protowire.ConsumeFieldValue(field, wire, data); n < 0 {
			return nil, protowire.ParseError(n)
		}

		// Keep a value of the option.
		if field == number {
			if wire != want {
				return nil, errors.Errorf("option %d has wire type %d, not %d", number, wire, want)
			}
			values = append(values, data[:n])
		}
		data = data[n:]
	}
	return values, nil
}
