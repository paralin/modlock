package peernet

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/aperturerobotics/go-websocket"
	"github.com/paralin/modlock/publish"
	"github.com/pkg/errors"
	"github.com/s4wave/spacewave/core/transport"
	"github.com/s4wave/spacewave/net/crypto"
	"github.com/s4wave/spacewave/net/peer"
)

// AdmitPath is where the service admits a signed-in peer to signaling for as
// long as its socket stays open.
const AdmitPath = "/api/signal/peer"

// admitPing is how often an open admission socket proves it is alive, inside
// the idle timeout of the proxies between the PC and the service.
const admitPing = 30 * time.Second

// admitRetryMax bounds the wait between attempts after a socket drops.
const admitRetryMax = 30 * time.Second

// rereadEvery is how often the admission reads the sign-in again when its
// source cannot watch, as on a file system without change events.
const rereadEvery = 5 * time.Second

// errRefused reports that the service refused the sign-in.
var errRefused = errors.New("the service refused the sign-in")

// SignIn is the creator's saved sign-in with the service. An empty Token
// means signed out.
type SignIn struct {
	// Token is the bearer credential.
	Token string
	// Account is the signed-in name.
	Account string
	// Expires is when the service stops taking Token; zero never.
	Expires time.Time
}

// SignInSource is where the peer reads the creator's saved sign-in.
type SignInSource interface {
	// Read returns the saved sign-in, empty while there is none or it
	// expired.
	Read() SignIn
	// Watch calls changed after each change to the saved sign-in until ctx
	// ends.
	Watch(ctx context.Context, changed func()) error
}

// SavedSignIn is the sign-in modlock login saves at a path for an origin.
type SavedSignIn struct {
	// Path is the saved session file.
	Path string
	// Origin is the service the sign-in is for.
	Origin string
}

// Read returns the saved sign-in for the origin.
func (s SavedSignIn) Read() SignIn {
	saved := publish.SavedSession(s.Path, s.Origin)
	if saved == nil {
		return SignIn{}
	}
	return SignIn{Token: saved.GetToken(), Account: saved.GetName(), Expires: time.UnixMilli(saved.GetExpiresAt())}
}

// Watch calls changed after each save or removal of the session file.
func (s SavedSignIn) Watch(ctx context.Context, changed func()) error {
	return publish.WatchSession(ctx, s.Path, changed)
}

// Admission holds a peer's admission to signaling at a service. It watches
// the saved sign-in and its expiry, so a sign-in, a sign-out or an expiry
// takes effect at once: it opens the socket with a new sign-in, closes the
// socket of a removed one, retries a dropped socket, and after a refusal
// waits for a different sign-in.
type Admission struct {
	// origin is the service, such as https://hyperline.gg.
	origin string
	// key is the peer's key, which signs each socket.
	key crypto.PrivKey
	// source reads and watches the saved sign-in.
	source SignInSource
	// wake asks a waiting Run to read the sign-in again.
	wake chan struct{}

	// mtx guards the fields below.
	mtx sync.Mutex
	// state is where the peer stands with the service.
	state AdmissionState
	// token is the sign-in of the current attempt, which a change of
	// sign-in changes even when the state stays.
	token string
	// account is the signed-in name of the current attempt.
	account string
	// err says why the last attempt failed, while connecting.
	err string
	// refused is the saved sign-in the service refused, which Run does not
	// try again.
	refused string
	// changed closes at the next change of state, token, account or err.
	changed chan struct{}
}

// NewAdmission constructs the admission of key at origin.
func NewAdmission(origin string, key crypto.PrivKey, source SignInSource) *Admission {
	return &Admission{origin: origin, key: key, source: source, wake: make(chan struct{}, 1), changed: make(chan struct{})}
}

// rouse asks Run to read the sign-in again, after the source changed or the
// sign-in expired. Wakes coalesce, since one read sees every change.
func (a *Admission) rouse() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// Snapshot returns the admission's state, signed-in name and last failure.
func (a *Admission) Snapshot() (AdmissionState, string, string) {
	a.mtx.Lock()
	defer a.mtx.Unlock()
	return a.state, a.account, a.err
}

// Changed returns a channel that closes at the admission's next change. Take
// it before Snapshot, so no change falls between the two.
func (a *Admission) Changed() <-chan struct{} {
	a.mtx.Lock()
	defer a.mtx.Unlock()
	return a.changed
}

// errSignedOut names the missing sign-in and what fixes it.
func (a *Admission) errSignedOut() error {
	return errors.Errorf("this PC is not signed in; modlock login signs in to %s, which connects the PCs", a.origin)
}

// errSignInRefused names the refused sign-in and what fixes it.
func (a *Admission) errSignInRefused() error {
	return errors.Errorf("%s refused the saved sign-in; modlock login signs in again", a.origin)
}

// Usable reports why the saved sign-in cannot admit the peer to signaling:
// none is saved, or the service refused it. Signaling introduces two peers
// only while both are admitted, so without a usable sign-in no link opens. It
// reads the sign-in itself, so a sign-in saved since Run last looked counts.
// Nil means the peer is admitted or on its way, since Run retries a dropped
// socket.
func (a *Admission) Usable() error {
	in := a.source.Read()
	switch {
	case in.Token == "":
		return a.errSignedOut()
	case in.Token == a.refusedToken():
		return a.errSignInRefused()
	}
	return nil
}

// Paused reports why the admission stopped, so no new link opens until the
// creator signs in again: Run found no sign-in, or the service refused it,
// and the saved sign-in still says so. Nil while the peer is admitted or on
// its way.
func (a *Admission) Paused() error {
	state, _, _ := a.Snapshot()
	switch state {
	case AdmissionState_ADMISSION_STATE_SIGNED_OUT, AdmissionState_ADMISSION_STATE_REFUSED:
		return a.Usable()
	}
	return nil
}

// AwaitSignIn waits until the saved sign-in is not token, and reports false
// if ctx ended first. The admission rereads the sign-in at each change and
// records it, so its next change is when to look again.
func (a *Admission) AwaitSignIn(ctx context.Context, token string) bool {
	for {
		changed := a.Changed()
		if a.source.Read().Token != token {
			return true
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return false
		}
	}
}

// set records the admission's state with the sign-in in and the attempt's
// failure. A refusal also records in as the refused sign-in.
func (a *Admission) set(state AdmissionState, in SignIn, err string) {
	a.mtx.Lock()
	defer a.mtx.Unlock()
	if state == AdmissionState_ADMISSION_STATE_REFUSED {
		a.refused = in.Token
	}
	if a.state == state && a.token == in.Token && a.account == in.Account && a.err == err {
		return
	}
	a.state, a.token, a.account, a.err = state, in.Token, in.Account, err
	close(a.changed)
	a.changed = make(chan struct{})
}

// refusedToken returns the saved sign-in the service refused, if any.
func (a *Admission) refusedToken() string {
	a.mtx.Lock()
	defer a.mtx.Unlock()
	return a.refused
}

// Run holds the admission until ctx ends.
func (a *Admission) Run(ctx context.Context) {
	// Read the sign-in again after each change to it and at its expiry.
	go a.watch(ctx)
	var expiry *time.Timer
	defer func() {
		if expiry != nil {
			expiry.Stop()
		}
	}()

	retry := time.Second
	for {
		// Without a usable sign-in, wait for a new one.
		in := a.source.Read()
		if expiry != nil {
			expiry.Stop()
		}
		if !in.Expires.IsZero() {
			//gostyle:timer deadline
			expiry = time.AfterFunc(time.Until(in.Expires), a.rouse)
		}
		if in.Token == "" || in.Token == a.refusedToken() {
			if in.Token == "" {
				a.set(AdmissionState_ADMISSION_STATE_SIGNED_OUT, in, "")
			}
			select {
			case <-a.wake:
				continue
			case <-ctx.Done():
				return
			}
		}

		// Hold the socket until it drops or the saved sign-in changes.
		a.set(AdmissionState_ADMISSION_STATE_CONNECTING, in, "")
		changed, err := a.holdUntilChanged(ctx, in.Token, func() {
			a.set(AdmissionState_ADMISSION_STATE_ADMITTED, in, "")
			retry = time.Second
		})
		if ctx.Err() != nil {
			return
		}
		if changed {
			continue
		}
		if errors.Is(err, errRefused) {
			a.set(AdmissionState_ADMISSION_STATE_REFUSED, in, "")
			continue
		}

		// Retry a dropped socket after a growing wait.
		a.set(AdmissionState_ADMISSION_STATE_CONNECTING, in, err.Error())
		select {
		//gostyle:timer backoff
		case <-time.After(retry):
		case <-a.wake:
		case <-ctx.Done():
			return
		}
		retry = min(retry*2, admitRetryMax)
	}
}

// watch rouses Run after each change to the saved sign-in until ctx ends. A
// source that cannot watch is read again every rereadEvery instead.
func (a *Admission) watch(ctx context.Context) {
	if err := a.source.Watch(ctx, a.rouse); err == nil || ctx.Err() != nil {
		return
	}
	//gostyle:timer deadline
	ticker := time.NewTicker(rereadEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			a.rouse()
		case <-ctx.Done():
			return
		}
	}
}

// holdUntilChanged holds the admission socket with token, and reports changed
// when a wake finds a different saved sign-in, such as after a sign-out or an
// expiry, so Run attempts again at once with the new one.
func (a *Admission) holdUntilChanged(ctx context.Context, token string, admitted func()) (bool, error) {
	// Cancel the socket when a wake reads a different sign-in.
	holdCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	watched := make(chan bool, 1)
	go func() {
		for {
			select {
			case <-a.wake:
				if a.source.Read().Token != token {
					watched <- true
					cancel()
					return
				}
			case <-holdCtx.Done():
				watched <- false
				return
			}
		}
	}()

	// Hold the socket, then wait for the watch to stop reading wakes.
	err := hold(holdCtx, a.origin, token, a.key, admitted)
	cancel()
	return <-watched, err
}

// hold opens key's admission socket at origin with the bearer token, calls
// admitted once it is open, and pings it until it drops or ctx ends.
func hold(ctx context.Context, origin, token string, key crypto.PrivKey, admitted func()) error {
	// Open the socket.
	conn, err := dialSigned(ctx, origin+AdmitPath, token, key)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	admitted()

	// Ping it until either side closes it.
	closed := conn.CloseRead(ctx)
	ticker := time.NewTicker(admitPing)
	defer ticker.Stop()
	for {
		select {
		case <-closed.Done():
			return errors.New("the service closed the admission socket")
		case <-ticker.C:
			if err := conn.Ping(closed); err != nil {
				return err
			}
		}
	}
}

// dialSigned opens a socket to url whose request key signed, carrying the
// bearer token. It returns errRefused when the service refuses the sign-in.
// The socket outlives ctx, which bounds only the handshake.
func dialSigned(ctx context.Context, url, token string, key crypto.PrivKey) (*websocket.Conn, error) {
	// Sign the request with the peer's key and carry the sign-in.
	pid, err := peer.IDFromPrivateKey(key)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if err := transport.SignHTTPRequest(request, nil, key, pid, SigningEnv); err != nil {
		return nil, err
	}
	request.Header.Set("Authorization", "Bearer "+token)

	// Open the socket; the service answers 401 to a sign-in it refuses.
	conn, response, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: request.Header})
	if err != nil && response != nil && response.StatusCode == http.StatusUnauthorized {
		return nil, errRefused
	}
	return conn, err
}
