// Package publish hands a built mod to a provider: hyperline.gg, an archive
// players unpack and run, or a GitHub release that holds the archive.
package publish

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/pkg/errors"
)

// DefaultOrigin is the service modlock publish uses by default.
const DefaultOrigin = "https://hyperline.gg"

// releasesPath is where the service takes a release.
const releasesPath = "/api/mods/releases"

// devLobbyJoinPath is where the service names a dev lobby's host session.
const devLobbyJoinPath = "/api/dev-lobby/join"

// maxResponseBytes bounds one response the command line reads.
const maxResponseBytes = 1 << 20

// uploadTimeout bounds a request that may carry a built mod.
const uploadTimeout = 10 * time.Minute

// readTimeout bounds every other request.
const readTimeout = 30 * time.Second

// contentType is the media type of every request and response body.
const contentType = "application/octet-stream"

// serviceCallPath answers a local session's call to a service its mod names,
// for the mod's signed-in developer.
const serviceCallPath = "/api/mods/services/call"

// Hyperline publishes to hyperline.gg or another service with its API.
type Hyperline struct {
	// Origin is the service, such as DefaultOrigin.
	Origin string
	// SessionFile holds the saved sign-in, readable only by the creator.
	SessionFile string
	// Session, when set, is the only sign-in used: the service neither reads
	// SessionFile nor signs in through the browser.
	Session *Session
	// Output receives the sign-in instructions.
	Output io.Writer
}

// Publish uploads mod with its notes, as a prerelease when it is one, and returns the release the service
// recorded. It signs in through the browser when no saved session is valid.
func (h *Hyperline) Publish(ctx context.Context, mod *Mod) (*Release, error) {
	// Pack the build for the service.
	body, err := packUpload(mod)
	if err != nil {
		return nil, err
	}

	// Upload it.
	release := &Release{}
	query := url.Values{"notes": {mod.Notes}}
	if mod.Prerelease {
		query.Set("prerelease", "1")
	}
	path := releasesPath + "?" + query.Encode()
	return release, h.signedSend(ctx, path, body, release)
}

// JoinDevLobby returns the host session of the dev lobby with id lobby, whose
// member the signed-in player is. It signs in through the browser when no
// saved session is valid.
func (h *Hyperline) JoinDevLobby(ctx context.Context, lobby string) (*DevLobbyHost, error) {
	body, err := (&DevLobbyJoin{Lobby: lobby}).MarshalVT()
	if err != nil {
		return nil, err
	}
	host := &DevLobbyHost{}
	return host, h.signedSend(ctx, devLobbyJoinPath, body, host)
}

// CallService sends one call a mod in a local session made to a service its
// mod.json names, as the saved session's developer, and returns the reply. It
// never signs in: without a usable saved session it fails, naming modlock
// login.
func (h *Hyperline) CallService(ctx context.Context, call *ServiceCall) ([]byte, error) {
	// Use only the saved session.
	if err := checkOrigin(h.Origin); err != nil {
		return nil, err
	}
	saved := SavedSession(h.SessionFile, h.Origin)
	if saved == nil {
		return nil, errors.Errorf("no saved sign-in for %s; run modlock login first", h.Origin)
	}

	// Send the call; a refused session needs a new sign-in.
	body, err := call.MarshalVT()
	if err != nil {
		return nil, err
	}
	answer := &ServiceAnswer{}
	err = h.send(ctx, serviceCallPath, saved.GetToken(), body, answer)
	if errors.Is(err, errSignIn) {
		return nil, errors.Errorf("you need to sign in to %s again; sign in with modlock login", h.Origin)
	}
	if err != nil {
		return nil, err
	}
	return answer.GetPayload(), nil
}

// errSignIn reports that the service refused the session.
var errSignIn = errors.New("sign in again")

// signedSend posts body to path with the saved session and decodes the answer
// into out, signing in again once when the service refuses the session.
func (h *Hyperline) signedSend(ctx context.Context, path string, body []byte, out decoder) error {
	// Send with the saved session, or a new one.
	if err := checkOrigin(h.Origin); err != nil {
		return err
	}
	token, err := h.token(ctx, false)
	if err != nil {
		return err
	}
	err = h.send(ctx, path, token, body, out)

	// Sign in again once if the service refused it.
	if errors.Is(err, errSignIn) {
		if token, err = h.token(ctx, true); err != nil {
			return err
		}
		err = h.send(ctx, path, token, body, out)
	}
	return err
}

// decoder is a message that decodes itself from an answer.
type decoder interface {
	// UnmarshalVT decodes the message from its binary form.
	UnmarshalVT(data []byte) error
}

// serviceRequest is one request to the service.
type serviceRequest struct {
	// method is the HTTP method.
	method string
	// path is the path with its query.
	path string
	// token is the bearer credential, or empty to send none.
	token string
	// body is the encoded message to send.
	body []byte
	// limit is the largest answer to read, in bytes.
	limit int64
	// timeout bounds the whole request.
	timeout time.Duration
}

// send posts body to path on the service and decodes the answer into out.
func (h *Hyperline) send(ctx context.Context, path, token string, body []byte, out decoder) error {
	return h.call(ctx, serviceRequest{
		method: http.MethodPost, path: path, token: token, body: body, limit: maxResponseBytes, timeout: uploadTimeout,
	}, out)
}

// call sends one request to the service and decodes the answer into out. It
// returns errSignIn when the service refuses the request's token.
func (h *Hyperline) call(ctx context.Context, call serviceRequest, out decoder) error {
	// Address the request to the service with the credential, if any.
	request, err := http.NewRequestWithContext(ctx, call.method, h.Origin+call.path, bytes.NewReader(call.body))
	if err != nil {
		return err
	}
	if call.method == http.MethodPost {
		request.Header.Set("Content-Type", contentType)
	}
	if call.token != "" {
		request.Header.Set("Authorization", "Bearer "+call.token)
	}

	// Send it and read the whole answer.
	response, err := (&http.Client{Timeout: call.timeout, CheckRedirect: refuseRedirect}).Do(request)
	if err != nil {
		return errors.Wrap(err, "reach "+h.Origin)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, call.limit+1))
	if err != nil {
		return errors.Wrap(err, "read the answer from "+h.Origin)
	}
	if int64(len(data)) > call.limit {
		return errors.Errorf("the answer from %s is larger than %d MiB", h.Origin, call.limit>>20)
	}

	// Decode the answer, or the service's explanation of a refusal.
	switch {
	case response.StatusCode == http.StatusOK:
		return errors.Wrap(out.UnmarshalVT(data), "decode the answer from "+h.Origin)
	case response.StatusCode == http.StatusUnauthorized && call.token != "":
		return errSignIn
	default:
		return refusal(h.Origin, response.Status, data)
	}
}

// refuseRedirect keeps a client from following a redirect, which must not
// carry a credential to another origin.
func refuseRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

// refusal returns the explanation in data, the body of a refused request's
// answer from origin, or its status when data explains nothing.
func refusal(origin, status string, data []byte) error {
	explained := &Error{}
	if explained.UnmarshalVT(data) != nil || explained.GetMessage() == "" {
		return errors.Errorf("%s answered %s", origin, status)
	}
	return errors.New(explained.GetMessage())
}

// CheckOrigin requires origin to be a service origin over HTTPS, or HTTP on
// loopback for a local service.
func CheckOrigin(origin string) error {
	return checkOrigin(origin)
}

// checkOrigin requires HTTPS, except on loopback for a local service.
func checkOrigin(origin string) error {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.User != nil {
		return errors.Errorf("%q is not a service origin such as %s", origin, DefaultOrigin)
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && parsed.Hostname() == "127.0.0.1") {
		return errors.Errorf("%s must use https", origin)
	}
	return nil
}
