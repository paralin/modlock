package mcp

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"
)

// TestJSON writes a value as text a model reads, with no characters escaped
// for a page, and fails for one JSON cannot hold.
func TestJSON(t *testing.T) {
	result, err := JSON(map[string]string{"a": "<b> & c"})
	if err != nil || len(result.Content) != 1 || result.Content[0].Text != `{"a":"<b> & c"}` {
		t.Errorf("got %v, %v", result, err)
	}
	if result, err := JSON(math.NaN()); result != nil || err == nil || !strings.Contains(err.Error(), "encode the result") {
		t.Errorf("got %v, %v; want a failure", result, err)
	}
}

// TestResult adds text and pictures in order, and says so when a text is
// empty.
func TestResult(t *testing.T) {
	data, err := json.Marshal(Text("").AddImage("image/png", []byte("png")).AddText("done").Content)
	want := `[{"type":"text","text":"(empty)"},{"type":"image","data":"cG5n","mimeType":"image/png"},{"type":"text","text":"done"}]`
	if err != nil || string(data) != want {
		t.Errorf("got %s, %v; want %s", data, err, want)
	}
}

// TestCallEmptyResult answers a tool that returns nothing with a list a
// client can read.
func TestCallEmptyResult(t *testing.T) {
	server := NewServer("test", "1", "")
	AddTool(server, Tool{Name: "quiet"}, func(context.Context, struct{}) (*Result, error) { return &Result{}, nil })
	r, refusal := parse([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"quiet","arguments":null}}`))
	if refusal != nil {
		t.Fatal(refusal)
	}
	if got := string(server.answer(t.Context(), r).encode()); got != `{"jsonrpc":"2.0","id":1,"result":{"content":[],"isError":false}}` {
		t.Errorf("answered %s", got)
	}
}

// TestEncodeFails answers a request whose result cannot be encoded with an
// internal error under the request's own ID.
func TestEncodeFails(t *testing.T) {
	answer := &response{JSONRPC: "2.0", ID: json.RawMessage(`"a"`), Result: math.Inf(1)}
	if got := string(answer.encode()); !strings.HasPrefix(got, `{"jsonrpc":"2.0","id":"a","error":{"code":-32603,`) {
		t.Errorf("answered %s", got)
	}
}

// TestParse tells a request from an answer, which the server never asked for,
// and refuses what is neither under the ID it could read.
func TestParse(t *testing.T) {
	for message, want := range map[string]string{
		`{"jsonrpc":"2.0","id":1,"result":{}}`:                              "",
		`{"jsonrpc":"2.0","id":1,"error":{"code":1}}`:                       "",
		`{"jsonrpc":"2.0","id":1}`:                                          `"id":1,"error":{"code":-32600`,
		`{"jsonrpc":"2.0"}`:                                                 `"id":null,"error":{"code":-32600`,
		`{"jsonrpc":2}`:                                                     `"id":null,"error":{"code":-32600`,
		`{"jsonrpc":"2.0","id":[1],"method":"ping"}`:                        "must be a string or a number",
		`{"jsonrpc":"2.0","id":-1,"method":"tools/call","params":["echo"]}`: `"id":-1,"error":{"code":-32602`,
	} {
		r, refusal := parse([]byte(message))
		if r != nil {
			t.Errorf("%s was read as a request", message)
		}
		if want == "" && refusal != nil || want != "" && (refusal == nil || !strings.Contains(string(refusal.encode()), want)) {
			t.Errorf("%s: refused with %v, want %q", message, refusal, want)
		}
	}
}
