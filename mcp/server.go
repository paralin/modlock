// Package mcp serves tools to programs over the Model Context Protocol:
// JSON-RPC 2.0 messages on standard input and output, or over HTTP on a
// loopback address. One Server speaks both the stateless 2026-07-28 revision
// and the revisions before it, which open with an initialize request.
package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"

	"github.com/pkg/errors"
)

// Modern is the stateless revision of the protocol, whose every request names
// its revision in its parameters.
const Modern = "2026-07-28"

// legacy are the revisions that open with initialize, newest first.
var legacy = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// The JSON-RPC and protocol error codes a server answers with.
const (
	codeParse              = -32700
	codeInvalidRequest     = -32600
	codeMethodNotFound     = -32601
	codeInvalidParams      = -32602
	codeInternal           = -32603
	codeHeaderMismatch     = -32020
	codeUnsupportedVersion = -32022
)

// Server answers a client's messages with its tools. Add every tool before it
// serves; after that any number of goroutines may use it.
type Server struct {
	// name and version identify the server to a client.
	name, version string
	// instructions tell the client's model how the tools go together.
	instructions string
	// tools are the tools in the order added.
	tools []*tool
}

// NewServer returns a server with no tools. A client may show instructions to
// its model.
func NewServer(name, version, instructions string) *Server {
	return &Server{name: name, version: version, instructions: instructions}
}

// request is a message from a client: a request, or a notification when it
// has no ID.
type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`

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
	// Name and Arguments are the tool to call and what to pass it.
	Name      string          `json:"name"`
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
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *wireError      `json:"error,omitempty"`
}

// wireError says why a request has no result.
type wireError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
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

// answer runs one request and returns its response.
func (s *Server) answer(ctx context.Context, r *request) *response {
	// Refuse a revision the server does not speak.
	if r.modern() && r.params.Meta.Version != Modern {
		refusal := fail(r.ID, codeUnsupportedVersion, "protocol version "+r.params.Meta.Version+" is not supported")
		refusal.Error.Data = map[string]any{"supported": supported(), "requested": r.params.Meta.Version}
		return refusal
	}

	// Run the method. A modern client has no handshake and no ping.
	var result map[string]any
	switch {
	case r.Method == "tools/list":
		result = map[string]any{"tools": s.listed()}
		if r.modern() {
			cacheable(result)
		}
	case r.Method == "tools/call":
		called, refusal := s.call(ctx, r)
		if refusal != nil {
			return refusal
		}
		result = called
	case r.Method == "server/discover" && r.modern():
		result = map[string]any{
			"supportedVersions": supported(),
			"capabilities":      capabilities(),
			"instructions":      s.instructions,
		}
		cacheable(result)
	case r.Method == "initialize" && !r.modern():
		version := legacy[0]
		if slices.Contains(legacy, r.params.Version) {
			version = r.params.Version
		}
		result = map[string]any{
			"protocolVersion": version,
			"capabilities":    capabilities(),
			"serverInfo":      s.info(),
			"instructions":    s.instructions,
		}
	case r.Method == "ping" && !r.modern():
		result = map[string]any{}
	default:
		return fail(r.ID, codeMethodNotFound, "the server has no method "+r.Method)
	}

	// Mark a modern result.
	if r.modern() {
		result["resultType"] = "complete"
		result["_meta"] = map[string]any{"io.modelcontextprotocol/serverInfo": s.info()}
	}
	return &response{JSONRPC: "2.0", ID: r.ID, Result: result}
}

// call runs the tool a tools/call request names, or refuses the request when
// there is none.
func (s *Server) call(ctx context.Context, r *request) (map[string]any, *response) {
	// Find the tool.
	at := slices.IndexFunc(s.tools, func(t *tool) bool { return t.Name == r.params.Name })
	if at < 0 {
		return nil, fail(r.ID, codeInvalidParams, "the server has no tool "+r.params.Name)
	}

	// Run it. A tool that fails still has a result, which the client's model
	// reads and can act on.
	result, err := s.tools[at].call(ctx, r.params.Arguments)
	if err != nil {
		result = Text(err.Error())
		result.IsError = true
	}
	content := result.Content
	if content == nil {
		content = []Content{}
	}
	return map[string]any{"content": content, "isError": result.IsError}, nil
}

// listed describes every tool to a client.
func (s *Server) listed() []any {
	listed := make([]any, len(s.tools))
	for i, t := range s.tools {
		listed[i] = t.listed()
	}
	return listed
}

// info identifies the server.
func (s *Server) info() map[string]any {
	return map[string]any{"name": s.name, "version": s.version}
}

// capabilities are what the server offers: a list of tools that never
// changes.
func capabilities() map[string]any {
	return map[string]any{"tools": map[string]any{}}
}

// supported lists every revision the server speaks, newest first.
func supported() []string { return append([]string{Modern}, legacy...) }

// cacheable marks a modern result that stays the same while the server runs
// and for every client, to be asked for again after an hour.
func cacheable(result map[string]any) {
	result["ttlMs"], result["cacheScope"] = 3600_000, "public"
}

// encode returns the response as one line of JSON.
func (r *response) encode() []byte {
	data, err := json.Marshal(r)
	if err != nil {
		data, _ = json.Marshal(fail(r.ID, codeInternal, errors.Wrap(err, "encode the result").Error()))
	}
	return data
}
