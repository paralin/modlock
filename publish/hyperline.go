// Package publish hands a built mod to a provider: hyperline.gg, an archive
// players unpack and run, or a GitHub release that holds the archive.
package publish

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/pkg/errors"
)

// DefaultOrigin is the service modlock publish uses by default.
const DefaultOrigin = "https://hyperline.gg"

// releasesPath is where the service takes a release.
const releasesPath = "/api/mods/releases"

// devLobbyJoinPath is where the service names a dev lobby's host session.
const devLobbyJoinPath = "/api/dev-lobby/join"

// maxUploadBytes is the largest compressed mod the service takes.
const maxUploadBytes = 96 << 20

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
	// Session is the only sign-in used when it is set: the service then neither
	// reads SessionFile nor signs in through the browser.
	Session *Session
	// Output receives the sign-in instructions.
	Output io.Writer
}

// Publish uploads mod with its notes, as a prerelease when it is one, and
// returns the release the service recorded. It signs in through the browser
// when no saved session is valid.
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
	return release, h.signed(ctx, post(releasesPath+"?"+query.Encode(), body), release)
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
	return host, h.signed(ctx, post(devLobbyJoinPath, body), host)
}

// CallService sends one call a mod in a local session made to a service its
// mod.json names, as the saved session's developer, and returns the reply. It
// never signs in: without a usable saved session it fails, naming modlock
// login.
func (h *Hyperline) CallService(ctx context.Context, call *ServiceCall) ([]byte, error) {
	// Use only the saved session.
	if err := CheckOrigin(h.Origin); err != nil {
		return nil, err
	}
	saved := SavedSession(h.SessionFile, h.Origin)
	if saved == nil {
		return nil, errors.Errorf("no saved sign-in for %s; run modlock login first", h.Origin)
	}

	// Send the call.
	body, err := call.MarshalVT()
	if err != nil {
		return nil, err
	}
	request := post(serviceCallPath, body)
	request.token = saved.GetToken()
	answer := &ServiceAnswer{}
	err = h.call(ctx, request, answer)

	// Name the way to sign in again.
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

// decoder is a message that decodes itself from an answer.
type decoder interface {
	// UnmarshalVT decodes the message from its binary encoding.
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
	// timeout bounds the whole request, or is zero for a stream.
	timeout time.Duration
	// identity asks for an answer without compression.
	identity bool
}

// get returns the request that reads path.
func get(path string) serviceRequest {
	return serviceRequest{method: http.MethodGet, path: path, limit: maxResponseBytes, timeout: readTimeout}
}

// post returns the request that sends body to path.
func post(path string, body []byte) serviceRequest {
	return serviceRequest{method: http.MethodPost, path: path, body: body, limit: maxResponseBytes, timeout: uploadTimeout}
}

// signed sends request with the creator's sign-in and decodes the answer into
// out. It signs in again once when the service refuses the session.
func (h *Hyperline) signed(ctx context.Context, request serviceRequest, out decoder) error {
	err := errSignIn
	for attempt := 0; attempt < 2 && errors.Is(err, errSignIn); attempt++ {
		session, signErr := h.session(ctx, attempt > 0)
		if signErr != nil {
			return signErr
		}
		request.token = session.GetToken()
		err = h.call(ctx, request, out)
	}
	return err
}

// session returns the given session, else the saved one, and signs in when
// none is saved or the service refused it. A given session is used or fails.
func (h *Hyperline) session(ctx context.Context, refused bool) (*Session, error) {
	// Read a sign-in only for a service that keeps it private.
	if err := CheckOrigin(h.Origin); err != nil {
		return nil, err
	}

	// Use a given session alone.
	if h.Session != nil {
		if refused || !usable(h.Session, h.Origin) {
			return nil, errors.Errorf("the given sign-in is not valid for %s", h.Origin)
		}
		return h.Session, nil
	}

	// Use the saved session while the service takes it.
	if saved := SavedSession(h.SessionFile, h.Origin); saved != nil && !refused {
		return saved, nil
	}
	return h.SignIn(ctx)
}

// call sends one request to the service and decodes the answer into out. It
// returns errSignIn when the service refuses the request's token, and the
// service's own explanation of any other refusal.
func (h *Hyperline) call(ctx context.Context, call serviceRequest, out decoder) error {
	// Send the request, and nothing it carries, only to a private service.
	response, err := h.do(ctx, call)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	// Read the whole answer, within its bound.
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

// do checks the service's origin, sends call to it with its credential, if
// any, and returns the response, whose body the caller closes. It follows no
// redirect, which must not carry a credential to another origin.
func (h *Hyperline) do(ctx context.Context, call serviceRequest) (*http.Response, error) {
	// Address the request to the service.
	if err := CheckOrigin(h.Origin); err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, call.method, h.Origin+call.path, bytes.NewReader(call.body))
	if err != nil {
		return nil, err
	}
	if call.method == http.MethodPost {
		request.Header.Set("Content-Type", contentType)
	}
	if call.token != "" {
		request.Header.Set("Authorization", "Bearer "+call.token)
	}
	if call.identity {
		request.Header.Set("Accept-Encoding", "identity")
	}

	// Send it, keeping a redirect as the answer.
	client := &http.Client{Timeout: call.timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := client.Do(request)
	return response, errors.Wrap(err, "reach "+h.Origin)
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

// SavedSession returns the session saved at path for origin, or nil when
// none is saved, it is for another origin, or it has expired.
func SavedSession(path, origin string) *Session {
	// Read the saved session, then keep it only while it is usable here.
	saved := &Session{}
	data, err := os.ReadFile(path)
	if err != nil || saved.UnmarshalJSON(data) != nil || !usable(saved, origin) {
		return nil
	}
	return saved
}

// usable reports whether session signs in to origin and has not expired.
func usable(session *Session, origin string) bool {
	return session.GetOrigin() == origin && session.GetToken() != "" && session.GetExpiresAt() > time.Now().UnixMilli()
}

// SignIn signs the creator in through the browser and saves the session for
// every later command, replacing any saved one.
func (h *Hyperline) SignIn(ctx context.Context) (*Session, error) {
	// Sign in only to a service that keeps the session private.
	if err := CheckOrigin(h.Origin); err != nil {
		return nil, err
	}

	// Sign in, then save the session beside modlock's other state.
	session, err := h.signIn(ctx)
	if err != nil {
		return nil, err
	}
	data, err := session.MarshalJSON()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(h.SessionFile), 0o700); err != nil {
		return nil, errors.Wrap(err, "save the sign-in")
	}
	if err := os.WriteFile(h.SessionFile, append(data, '\n'), 0o600); err != nil {
		return nil, errors.Wrap(err, "save the sign-in")
	}
	return session, nil
}

// SignOut removes the saved session. Signing out when signed out does nothing.
func (h *Hyperline) SignOut() error {
	if err := os.Remove(h.SessionFile); err != nil && !os.IsNotExist(err) {
		return errors.Wrap(err, "remove the sign-in")
	}
	return nil
}

// signIn sends the creator to the service's sign-in page and trades the
// code it hands back to a loopback listener for a session. A one-use state
// binds the callback to this attempt, and the verifier proves it to the
// service.
func (h *Hyperline) signIn(ctx context.Context) (*Session, error) {
	// Listen on loopback for the callback with fresh secrets for this attempt.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, errors.Wrap(err, "listen for the sign-in")
	}
	defer listener.Close()
	verifier, state := randomToken(), randomToken()
	challenge := sha256.Sum256([]byte(verifier))
	callback := "http://" + listener.Addr().String() + "/callback"

	// Take the first callback that carries this attempt's state.
	codes := make(chan string, 1)
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: takeCode(state, codes)}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()

	// Send the creator to the sign-in page, and print it in case no browser
	// opens.
	page := h.Origin + "/desktop/authorize?" + url.Values{
		"callback":  {callback},
		"challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"state":     {state},
	}.Encode()
	_, _ = io.WriteString(h.Output, "Sign in to "+h.Origin+" in your browser:\n  "+page+"\n")
	_ = openURL(page)
	var code string
	select {
	case code = <-codes:
	case <-ctx.Done():
		return nil, errors.Wrap(ctx.Err(), "wait for the sign-in")
	}

	// Trade the code and verifier for a session.
	exchange, err := (&SignInExchange{Code: code, Verifier: verifier}).MarshalVT()
	if err != nil {
		return nil, err
	}
	signedIn := &SignedIn{}
	if err := h.call(ctx, post("/api/identity/desktop/exchange", exchange), signedIn); err != nil {
		return nil, errors.Wrap(err, "finish the sign-in")
	}
	if signedIn.GetToken() == "" {
		return nil, errors.New("the sign-in returned no session")
	}
	_, _ = io.WriteString(h.Output, "Signed in as "+signedIn.GetAccount().GetDisplayName()+"\n")
	return &Session{
		Origin:    h.Origin,
		Token:     signedIn.GetToken(),
		ExpiresAt: signedIn.GetExpiresAt(),
		Name:      signedIn.GetAccount().GetDisplayName(),
	}, nil
}

// CheckOrigin requires origin to be a service origin over HTTPS, or HTTP on
// loopback for a local service.
func CheckOrigin(origin string) error {
	// Take a bare origin, over a scheme that keeps the session private.
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.User != nil {
		return errors.Errorf("%q is not a service origin such as %s", origin, DefaultOrigin)
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && parsed.Hostname() == "127.0.0.1") {
		return errors.Errorf("%s must use https", origin)
	}
	return nil
}

// takeCode handles the loopback sign-in callback, accepting the first
// request that carries state and a code and refusing any later one.
func takeCode(state string, codes chan<- string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		values := r.URL.Query()
		if r.URL.Path != "/callback" || subtle.ConstantTimeCompare([]byte(values.Get("state")), []byte(state)) != 1 || values.Get("code") == "" {
			http.Error(w, "This sign-in link is not for this modlock. Start publishing again.", http.StatusBadRequest)
			return
		}
		select {
		case codes <- values.Get("code"):
			_, _ = io.WriteString(w, "Signed in. Return to modlock; you can close this tab.\n")
		default:
			http.Error(w, "This sign-in link was already used.", http.StatusConflict)
		}
	}
}

// randomToken returns 256 random bits, URL-safe.
func randomToken() string {
	var token [32]byte
	_, _ = rand.Read(token[:])
	return base64.RawURLEncoding.EncodeToString(token[:])
}

// openURL opens page in the creator's browser.
func openURL(page string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", page).Start()
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", page).Start()
	default:
		return exec.Command("xdg-open", page).Start()
	}
}

// packUpload returns mod packed for the service, or an error when it is larger
// than the service takes.
func packUpload(mod *Mod) ([]byte, error) {
	// Pack the mod, then hold it to the service's bound.
	body, err := packTar(mod)
	if err != nil {
		return nil, err
	}
	if len(body) > maxUploadBytes {
		return nil, errors.New("the built mod exceeds 96 MiB compressed")
	}
	return body, nil
}

// packTar returns mod's shipped files plus any private symbol sidecars as a
// gzip-compressed tar for the Hyperline publishing service.
func packTar(mod *Mod) ([]byte, error) {
	// Write each file into the tar inside the gzip stream.
	files, err := mod.Files()
	if err != nil {
		return nil, err
	}
	files = append(files, mod.SymbolFiles()...)
	var buf bytes.Buffer
	compressed := gzip.NewWriter(&buf)
	archive := tar.NewWriter(compressed)
	for _, name := range files {
		data, err := os.ReadFile(filepath.Join(mod.Dir, filepath.FromSlash(name)))
		if err != nil {
			return nil, errors.Wrap(err, "pack the built mod")
		}
		header := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)), ModTime: time.Now()}
		if err := archive.WriteHeader(header); err != nil {
			return nil, err
		}
		if _, err := archive.Write(data); err != nil {
			return nil, err
		}
	}

	// Close both writers so the stream ends cleanly.
	if err := archive.Close(); err != nil {
		return nil, err
	}
	if err := compressed.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
