package mcp

import (
	"context"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/pkg/errors"
)

// Endpoint is the path the server answers at over HTTP.
const Endpoint = "/mcp"

// ListenLoopback listens on address, a loopback host and a port. It refuses
// any other host, since whoever reaches the server runs its tools.
func ListenLoopback(address string) (net.Listener, error) {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return nil, errors.Wrap(err, "read the address")
	}
	if !loopback(host) {
		return nil, errors.Errorf(
			"%s is not a loopback address; whoever reaches the server can run commands on this computer, so give one such as 127.0.0.1:7778",
			address,
		)
	}
	return net.Listen("tcp", address)
}

// ServeHTTP answers clients on listener until ctx ends, then ends the calls in
// progress and returns once they have.
func (s *Server) ServeHTTP(ctx context.Context, listener net.Listener) error {
	// Shut down when ctx ends, giving the calls in progress a moment.
	server := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(stopped)
		limited, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeGrace)
		defer cancel()
		if server.Shutdown(limited) != nil {
			_ = server.Close()
		}
	})

	// Serve until then, and wait for the shutdown once it began.
	err := server.Serve(listener)
	if !stop() {
		<-stopped
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Handler returns the server's HTTP endpoint. It answers only requests
// addressed to a loopback host, and only pages served from one: a web page
// that points its own name at this computer still sends that name, and a page
// elsewhere sends its own origin.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Refuse a page that reaches for this computer.
		if !loopbackAuthority(r.Host) {
			http.Error(w, "the Host header must name a loopback address", http.StatusForbidden)
			return
		}
		for _, origin := range r.Header.Values("Origin") {
			if !loopbackOrigin(origin) {
				http.Error(w, "the Origin header must name a loopback address", http.StatusForbidden)
				return
			}
		}

		// Take only messages. The server starts no messages of its own, so it
		// has no stream to offer.
		if r.URL.Path != Endpoint {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "send messages with POST", http.StatusMethodNotAllowed)
			return
		}
		if kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || kind != "application/json" {
			http.Error(w, "send application/json", http.StatusUnsupportedMediaType)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMessage))
		if err != nil {
			http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
			return
		}
		s.post(w, r, body)
	})
}

// post answers the message in body.
func (s *Server) post(w http.ResponseWriter, r *http.Request, body []byte) {
	// Read the message, and hold a request's headers to it.
	message, answer := parse(body)
	if message != nil {
		answer = checkHeaders(r.Header, message)
	}
	switch {
	case answer != nil:
	case message == nil || message.notification():
		w.WriteHeader(http.StatusAccepted)
		return
	default:
		// The request's context ends when the client hangs up, which is how
		// it cancels a call over HTTP.
		if answer = s.answer(r.Context(), message); r.Context().Err() != nil {
			return
		}
	}

	// Pick the status a client may act on without reading the body.
	status := http.StatusOK
	if answer.Error != nil {
		switch answer.Error.Code {
		case codeParse, codeInvalidRequest, codeHeaderMismatch, codeUnsupportedVersion:
			status = http.StatusBadRequest
		case codeMethodNotFound:
			if message != nil && message.modern() {
				status = http.StatusNotFound
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(answer.encode())
}

// checkHeaders returns a refusal when the headers that describe a message to
// the network do not match it. A legacy message carries only its version, and
// the first one not even that.
func checkHeaders(header http.Header, r *request) *response {
	// A legacy message is done once its version is one the server speaks.
	version := header.Get("MCP-Protocol-Version")
	if !r.modern() {
		if version == "" || slices.Contains(legacy, version) {
			return nil
		}
		if version != Modern {
			return refuseVersion(r.ID, version)
		}
	}

	// Compare each header that the message repeats.
	expected := [][2]string{{"MCP-Protocol-Version", r.params.Meta.Version}, {"Mcp-Method", r.Method}}
	if r.Method == "tools/call" {
		expected = append(expected, [2]string{"Mcp-Name", r.params.Name})
	}
	for _, pair := range expected {
		if got := strings.TrimSpace(header.Get(pair[0])); got != pair[1] {
			return fail(r.ID, codeHeaderMismatch, "the "+pair[0]+" header does not match the message")
		}
	}
	return nil
}

// loopbackOrigin reports whether a page's origin is on this computer. The
// null origin of a sandboxed page or a local file is not.
func loopbackOrigin(origin string) bool {
	parsed, err := url.Parse(origin)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && loopbackAuthority(parsed.Host)
}

// loopbackAuthority reports whether a host with an optional port is this
// computer's loopback.
func loopbackAuthority(authority string) bool {
	parsed, err := url.Parse("http://" + authority)
	return err == nil && parsed.Host == authority && loopback(parsed.Hostname())
}

// loopback reports whether host is a loopback IP address, or localhost, which
// no web site can point elsewhere.
func loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
