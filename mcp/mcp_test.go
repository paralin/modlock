package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pkg/errors"
)

// echoArgs are the test tool's arguments, one of each kind.
type echoArgs struct {
	Text  string            `json:"text" doc:"What to say."`
	Count int               `json:"count,omitempty" min:"1" max:"3"`
	Tone  string            `json:"tone,omitempty" enum:"calm,loud"`
	At    *[2]float64       `json:"at,omitempty"`
	Named map[string]string `json:"named,omitempty"`
	Under *struct {
		On *bool `json:"on"`
	} `json:"under,omitempty"`
}

// newTestServer returns a server with a tool that echoes, one that fails and
// one that runs until it is canceled, which it reports on canceled.
func newTestServer() (server *Server, canceled chan struct{}) {
	server = NewServer("test", "1.2.3", "Use echo.")
	canceled = make(chan struct{}, 1)
	AddTool(server, Tool{Name: "echo", Title: "Echo", Description: "Say it back.", ReadOnly: true}, func(_ context.Context, args echoArgs) (*Result, error) {
		return Text(args.Text), nil
	})
	AddTool(server, Tool{Name: "fail"}, func(context.Context, struct{}) (*Result, error) {
		return nil, errors.New("it broke")
	})
	AddTool(server, Tool{Name: "wait"}, func(ctx context.Context, _ struct{}) (*Result, error) {
		<-ctx.Done()
		canceled <- struct{}{}
		return nil, ctx.Err()
	})
	return server, canceled
}

// modernMeta is the _meta member of a modern request.
const modernMeta = `"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}`

// answers are requests with a part each answer must hold, which both
// transports give.
var answers = []struct{ name, request, want string }{
	{"initialize", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`, `"protocolVersion":"2025-06-18"`},
	{"initialize with an unknown version", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`, `"protocolVersion":"2025-11-25"`},
	{"ping", `{"jsonrpc":"2.0","id":"p","method":"ping"}`, `{"jsonrpc":"2.0","id":"p","result":{}}`},
	{"list", `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, `"required":["text"]`},
	{"call", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"echo","arguments":{"text":"hi","count":2,"tone":"loud","at":[1,2.5],"named":{"a":"b"},"under":{"on":true}}}}`, `"result":{"content":[{"type":"text","text":"hi"}],"isError":false}`},
	{"failed call", `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"fail"}}`, `"text":"it broke"}],"isError":true`},
	{"unknown tool", `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"nope"}}`, `"code":-32602`},
	{"missing argument", `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"echo"}}`, `text is missing`},
	{"unknown argument", `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"echo","arguments":{"text":"a","txet":1}}}`, `there is no argument txet`},
	{"wrong kind", `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"echo","arguments":{"text":"a","count":1.5}}}`, `count must be an integer`},
	{"out of bounds", `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"echo","arguments":{"text":"a","count":4}}}`, `count must be at most 3`},
	{"outside the enum", `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"echo","arguments":{"text":"a","tone":"odd"}}}`, `tone must be one of calm, loud`},
	{"wrong length", `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"echo","arguments":{"text":"a","at":[1]}}}`, `at takes 2 items, not 1`},
	{"nested argument", `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"echo","arguments":{"text":"a","under":{"on":"yes"}}}}`, `under.on must be a boolean`},
	{"unknown method", `{"jsonrpc":"2.0","id":7,"method":"resources/list"}`, `"code":-32601`},
	{"batch", `[{"jsonrpc":"2.0","id":8,"method":"ping"}]`, `"code":-32600`},
	{"not JSON", `{"jsonrpc":`, `"id":null,"error":{"code":-32700`},
	{"null id", `{"jsonrpc":"2.0","id":null,"method":"ping"}`, `"code":-32600`},
	{"no version", `{"id":9,"method":"ping"}`, `"code":-32600`},
	{"modern discovery", `{"jsonrpc":"2.0","id":10,"method":"server/discover","params":{` + modernMeta + `}}`, `"supportedVersions":["2026-07-28","2025-11-25"`},
	{"modern call", `{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{` + modernMeta + `,"name":"echo","arguments":{"text":"hi"}}}`, `"resultType":"complete"`},
	{"modern list", `{"jsonrpc":"2.0","id":12,"method":"tools/list","params":{` + modernMeta + `}}`, `"cacheScope":"public"`},
	{"modern ping", `{"jsonrpc":"2.0","id":13,"method":"ping","params":{` + modernMeta + `}}`, `"code":-32601`},
	{"future version", `{"jsonrpc":"2.0","id":14,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2999-01-01"}}}`, `"requested":"2999-01-01"`},
}

// TestStdio answers a script of requests one line each, cancels a call, skips
// what takes no answer, and lets calls finish when the client leaves.
func TestStdio(t *testing.T) {
	// Serve a client on pipes.
	server, canceled := newTestServer()
	fromClient, toServer := io.Pipe()
	fromServer, toClient := io.Pipe()
	ended := make(chan error, 1)
	go func() { ended <- server.ServeStdio(t.Context(), fromClient, toClient) }()
	lines := bufio.NewScanner(fromServer)
	send := func(message string) {
		t.Helper()
		if _, err := io.WriteString(toServer, message+"\n"); err != nil {
			t.Fatal(err)
		}
	}
	next := func() string {
		t.Helper()
		if !lines.Scan() {
			t.Fatal("the server left")
		}
		if !json.Valid(lines.Bytes()) {
			t.Fatalf("not JSON: %s", lines.Text())
		}
		return lines.Text()
	}

	// Ask each question.
	for _, c := range answers {
		send(c.request)
		if got := next(); !strings.Contains(got, c.want) {
			t.Errorf("%s: got %s, want it to hold %s", c.name, got, c.want)
		}
	}

	// A call in progress holds up no other, refuses a second with its id, and
	// ends without an answer when canceled. Neither a notification nor an
	// answer gets one.
	send(`{"jsonrpc":"2.0","id":"slow","method":"tools/call","params":{"name":"wait"}}`)
	send(`{"jsonrpc":"2.0","id":"slow","method":"ping"}`)
	if got := next(); !strings.Contains(got, "still running") {
		t.Errorf("a second request with the id got %s", got)
	}
	send(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	send(`{"jsonrpc":"2.0","id":99,"result":{}}`)
	send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":"slow"}}`)
	<-canceled
	send(`{"jsonrpc":"2.0","id":"after","method":"ping"}`)
	if got := next(); !strings.Contains(got, `"id":"after"`) {
		t.Errorf("after the cancellation got %s", got)
	}

	// The last call still gets its answer after the client closes its end.
	send(`{"jsonrpc":"2.0","id":"last","method":"ping"}`)
	_ = toServer.Close()
	if got := next(); !strings.Contains(got, `"id":"last"`) {
		t.Errorf("after closing got %s", got)
	}
	if err := <-ended; err != nil {
		t.Error(err)
	}
}

// post sends body to the server at url with headers, given as name and value
// pairs, and returns the status and the body.
func post(t *testing.T, method, url, body string, headers ...string) (int, string) {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	for i := 0; i < len(headers); i += 2 {
		if headers[i] == "Host" {
			request.Host = headers[i+1]
			continue
		}
		request.Header.Set(headers[i], headers[i+1])
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(answer)
}

// describing returns the headers that describe a modern request.
func describing(t *testing.T, body string) []string {
	t.Helper()
	r, _ := parse([]byte(body))
	if r == nil || !r.modern() {
		return nil
	}
	headers := []string{"MCP-Protocol-Version", r.params.Meta.Version, "Mcp-Method", r.Method}
	if r.params.Name != "" {
		headers = append(headers, "Mcp-Name", r.params.Name)
	}
	return headers
}

// TestHTTP answers the same script over HTTP, with statuses that fit.
func TestHTTP(t *testing.T) {
	server, canceled := newTestServer()
	listening := httptest.NewServer(server.Handler())
	defer listening.Close()
	url := listening.URL + Endpoint
	for _, c := range answers {
		status, got := post(t, "POST", url, c.request, describing(t, c.request)...)
		if !strings.Contains(got, c.want) {
			t.Errorf("%s: got %s, want it to hold %s", c.name, got, c.want)
		}
		want := http.StatusOK
		switch c.name {
		case "batch", "not JSON", "null id", "no version", "future version":
			want = http.StatusBadRequest
		case "modern ping":
			want = http.StatusNotFound
		}
		if status != want {
			t.Errorf("%s: status %d, want %d", c.name, status, want)
		}
	}

	// Requests the transport itself answers.
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	modern := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{` + modernMeta + `,"name":"echo","arguments":{"text":"hi"}}}`
	for _, c := range []struct {
		name, method, url, body string
		headers                 []string
		want                    int
	}{
		{"notification", "POST", url, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil, http.StatusAccepted},
		{"stream", "GET", url, "", nil, http.StatusMethodNotAllowed},
		{"end of session", "DELETE", url, "", nil, http.StatusMethodNotAllowed},
		{"another path", "POST", listening.URL + "/", list, nil, http.StatusNotFound},
		{"form", "POST", url, list, []string{"Content-Type", "text/plain"}, http.StatusUnsupportedMediaType},
		{"known version", "POST", url, list, []string{"MCP-Protocol-Version", "2025-06-18"}, http.StatusOK},
		{"unknown version", "POST", url, list, []string{"MCP-Protocol-Version", "1.0"}, http.StatusBadRequest},
		{"version header alone", "POST", url, list, []string{"MCP-Protocol-Version", Modern}, http.StatusBadRequest},
		{"modern without headers", "POST", url, modern, nil, http.StatusBadRequest},
		{"another method", "POST", url, modern, []string{"MCP-Protocol-Version", Modern, "Mcp-Method", "tools/list", "Mcp-Name", "echo"}, http.StatusBadRequest},
		{"another tool", "POST", url, modern, []string{"MCP-Protocol-Version", Modern, "Mcp-Method", "tools/call", "Mcp-Name", "fail"}, http.StatusBadRequest},
	} {
		if status, body := post(t, c.method, c.url, c.body, c.headers...); status != c.want {
			t.Errorf("%s: status %d, want %d: %s", c.name, status, c.want, body)
		}
	}

	// Hanging up cancels the call.
	ctx, hangUp := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer hangUp()
	request, err := http.NewRequestWithContext(ctx, "POST", url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"wait"}}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	if response, err := http.DefaultClient.Do(request); err == nil {
		_ = response.Body.Close()
		t.Error("a call that never ends got an answer")
	}
	<-canceled
}

// TestHTTPRefusesWebPages answers no page from elsewhere, including one whose
// own name was pointed at this computer after it loaded, which then sends that
// name as both its Host and its Origin.
func TestHTTPRefusesWebPages(t *testing.T) {
	server, _ := newTestServer()
	listening := httptest.NewServer(server.Handler())
	defer listening.Close()
	_, port, err := net.SplitHostPort(listening.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for _, c := range []struct {
		host, origin string
		want         int
	}{
		{"127.0.0.1:" + port, "", http.StatusOK},
		{"localhost:" + port, "http://localhost:" + port, http.StatusOK},
		{"[::1]:" + port, "http://127.0.0.1:6274", http.StatusOK},
		{"rebound.example:" + port, "http://rebound.example:" + port, http.StatusForbidden},
		{"rebound.example:" + port, "", http.StatusForbidden},
		{"127.0.0.1:" + port, "http://rebound.example:" + port, http.StatusForbidden},
		{"127.0.0.1:" + port, "https://evil.example", http.StatusForbidden},
		{"127.0.0.1:" + port, "http://localhost.evil.example", http.StatusForbidden},
		{"127.0.0.1:" + port, "http://127.0.0.1@evil.example", http.StatusForbidden},
		{"127.0.0.1:" + port, "null", http.StatusForbidden},
		{"127.0.0.1:" + port, "file://", http.StatusForbidden},
		{"localhost.evil.example", "", http.StatusForbidden},
		{"192.168.1.5:" + port, "", http.StatusForbidden},
		{"0.0.0.0:" + port, "", http.StatusForbidden},
	} {
		headers := []string{"Host", c.host}
		if c.origin != "" {
			headers = append(headers, "Origin", c.origin)
		}
		status, body := post(t, "POST", listening.URL+Endpoint, ping, headers...)
		if status != c.want {
			t.Errorf("Host %s, Origin %s: status %d, want %d", c.host, c.origin, status, c.want)
		}
		if status == http.StatusForbidden && strings.Contains(body, "jsonrpc") {
			t.Errorf("Host %s, Origin %s: refused with an answer %s", c.host, c.origin, body)
		}
	}
}

// TestListenLoopback listens on this computer only, and stops with its
// context.
func TestListenLoopback(t *testing.T) {
	for _, address := range []string{"0.0.0.0:0", ":0", "192.168.1.5:0", "example.com:0", "127.0.0.1"} {
		if listener, err := ListenLoopback(address); err == nil {
			_ = listener.Close()
			t.Errorf("listened on %s", address)
		}
	}
	listener, err := ListenLoopback("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server, _ := newTestServer()
	ctx, cancel := context.WithCancel(t.Context())
	ended := make(chan error, 1)
	go func() { ended <- server.ServeHTTP(ctx, listener) }()
	if status, _ := post(t, "POST", "http://"+listener.Addr().String()+Endpoint, `{"jsonrpc":"2.0","id":1,"method":"ping"}`); status != http.StatusOK {
		t.Errorf("status %d", status)
	}
	cancel()
	if err := <-ended; err != nil {
		t.Error(err)
	}
}
