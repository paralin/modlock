package mcp

import (
	"bytes"
	"encoding/json"

	"github.com/pkg/errors"
)

// The JSON-RPC and protocol error codes a server answers with.
const (
	// codeParse refuses a message that is not JSON.
	codeParse = -32700
	// codeInvalidRequest refuses JSON that is no request.
	codeInvalidRequest = -32600
	// codeMethodNotFound refuses a method the server does not have.
	codeMethodNotFound = -32601
	// codeInvalidParams refuses parameters the method does not take.
	codeInvalidParams = -32602
	// codeInternal reports a result that could not be encoded.
	codeInternal = -32603
	// codeHeaderMismatch refuses HTTP headers that describe another message.
	codeHeaderMismatch = -32020
	// codeUnsupportedVersion refuses a revision the server does not speak.
	codeUnsupportedVersion = -32022
)

// request is a message from a client: a request, or a notification when it
// has no ID.
type request struct {
	// JSONRPC is the version of JSON-RPC, always 2.0.
	JSONRPC string `json:"jsonrpc"`
	// ID is the client's name for the request, a string or a number, or
	// empty in a notification.
	ID json.RawMessage `json:"id"`
	// Method is what the client asks for.
	Method string `json:"method"`
	// Params are the method's parameters as sent.
	Params json.RawMessage `json:"params"`

	// params are the parameters read from Params.
	params params
}

// params are the parameters of every method the server has.
type params struct {
	// Meta describes a modern request.
	Meta struct {
		// Version is the revision the request follows, or empty in a legacy
		// one.
		Version string `json:"io.modelcontextprotocol/protocolVersion"`
	} `json:"_meta"`
	// Version is the revision an initialize request asks for.
	Version string `json:"protocolVersion"`
	// Name is the tool to call.
	Name string `json:"name"`
	// Arguments are what to pass the tool.
	Arguments json.RawMessage `json:"arguments"`
	// RequestID is the request a cancellation ends.
	RequestID json.RawMessage `json:"requestId"`
}

// modern reports whether the request follows a revision without a handshake.
func (r *request) modern() bool { return r.params.Meta.Version != "" }

// notification reports whether the message takes no answer.
func (r *request) notification() bool { return len(r.ID) == 0 }

// response answers one request.
type response struct {
	// JSONRPC is the version of JSON-RPC, always 2.0.
	JSONRPC string `json:"jsonrpc"`
	// ID is the ID of the request it answers, or null when that could not be
	// read.
	ID json.RawMessage `json:"id"`
	// Result is what the method returned, or nil when the request failed.
	Result any `json:"result,omitempty"`
	// Error says why there is no result, or is nil.
	Error *wireError `json:"error,omitempty"`
}

// wireError says why a request has no result.
type wireError struct {
	// Code is one of the codes above.
	Code int `json:"code"`
	// Message says what is wrong in words.
	Message string `json:"message"`
	// Data holds what a client may act on, for a code that defines it.
	Data any `json:"data,omitempty"`
}

// fail returns the response that refuses the request with id, or a message
// whose ID could not be read when id is empty.
func fail(id json.RawMessage, code int, message string) *response {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return &response{JSONRPC: "2.0", ID: id, Error: &wireError{Code: code, Message: message}}
}

// parse reads one message. It returns a refusal for one that is not a valid
// request, and neither for an answer, since the server asks nothing.
func parse(message []byte) (*request, *response) {
	// Read the envelope.
	message = bytes.TrimSpace(message)
	if !json.Valid(message) {
		return nil, fail(nil, codeParse, "the message is not JSON")
	}
	if message[0] != '{' {
		return nil, fail(nil, codeInvalidRequest, "send one JSON-RPC request at a time; batches are not supported")
	}
	var r request
	if err := json.Unmarshal(message, &r); err != nil {
		return nil, fail(nil, codeInvalidRequest, "the message is not a JSON-RPC request")
	}

	// Check that it can be answered.
	if len(r.ID) != 0 && r.ID[0] != '"' && r.ID[0] != '-' && (r.ID[0] < '0' || r.ID[0] > '9') {
		return nil, fail(nil, codeInvalidRequest, "a request's id must be a string or a number")
	}
	switch {
	case r.JSONRPC != "2.0":
		return nil, fail(r.ID, codeInvalidRequest, `the message does not say "jsonrpc": "2.0"`)
	case r.Method == "" && len(r.ID) != 0:
		var answer struct{ Result, Error json.RawMessage }
		if json.Unmarshal(message, &answer) == nil && (answer.Result != nil || answer.Error != nil) {
			return nil, nil
		}
		fallthrough
	case r.Method == "":
		return nil, fail(r.ID, codeInvalidRequest, "the request names no method")
	}

	// Read the parameters, which are always an object.
	if len(r.Params) != 0 {
		if err := json.Unmarshal(r.Params, &r.params); err != nil {
			return nil, fail(r.ID, codeInvalidParams, "the request's params do not fit "+r.Method)
		}
	}
	return &r, nil
}

// encode returns the response as one line of JSON.
func (r *response) encode() []byte {
	data, err := json.Marshal(r)
	if err != nil {
		data, _ = json.Marshal(fail(r.ID, codeInternal, errors.Wrap(err, "encode the result").Error()))
	}
	return data
}
