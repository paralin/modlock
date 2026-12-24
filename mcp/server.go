// Package mcp serves tools to programs over the Model Context Protocol:
// JSON-RPC 2.0 messages on standard input and output, or over HTTP on a
// loopback address. One Server speaks both the stateless 2026-07-28 revision
// and the revisions before it, which open with an initialize request.
package mcp

import (
	"context"
	"encoding/json"
	"slices"
)

// Modern is the stateless revision of the protocol, whose every request names
// its revision in its parameters.
const Modern = "2026-07-28"

// legacy are the revisions that open with initialize, newest first.
var legacy = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// Server answers a client's messages with its tools. Add every tool before it
// serves; after that any number of goroutines may use it.
type Server struct {
	// name identifies the server to a client.
	name string
	// version is the server's own version, which a client may show.
	version string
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

// answer runs one request and returns its response.
func (s *Server) answer(ctx context.Context, r *request) *response {
	// Refuse a revision the server does not speak.
	if r.modern() && r.params.Meta.Version != Modern {
		return refuseVersion(r.ID, r.params.Meta.Version)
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

// refuseVersion refuses the request with id for following a revision the
// server does not speak.
func refuseVersion(id json.RawMessage, version string) *response {
	refusal := fail(id, codeUnsupportedVersion, "protocol version "+version+" is not supported")
	refusal.Error.Data = map[string]any{"supported": supported(), "requested": version}
	return refusal
}

// add adds a tool after those there are.
func (s *Server) add(t *tool) { s.tools = append(s.tools, t) }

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
