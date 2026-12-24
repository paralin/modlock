package publish

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/pkg/errors"
)

const (
	// linkEventsPath streams the mod's playtest events.
	linkEventsPath = "/api/link/events"
	// linkSayPath posts the mod's line to a lobby.
	linkSayPath = "/api/link/say"
	// linkProblemsPath lists the mod's problems, and names one below it.
	linkProblemsPath = "/api/link/problems"
	// linkLogsPath reads the mod's log lines.
	linkLogsPath = "/api/link/logs"
	// linkLobbiesPath lists the mod's active lobbies.
	linkLobbiesPath = "/api/link/lobbies"
	// linkReleasesPath lists the mod's published releases.
	linkReleasesPath = "/api/link/releases"
	// linkPublishPath takes a prerelease of the mod.
	linkPublishPath = "/api/link/publish"
)

// maxReleasesBytes bounds the answer that lists every release of a mod, each
// with its settings and games.
const maxReleasesBytes = 64 << 20

// sayAttempts is how often Say sends one line before it reports that the
// service cannot be reached.
const sayAttempts = 3

// ErrLinkEnded reports that the service no longer takes a link's key.
var ErrLinkEnded = errors.New("this playtest link has ended; make a new one on the mod's page and run modlock link CODE")

// Linked calls the service for one mod with its link's key. The key names the
// mod, so a call that takes a slug for Hyperline's sake ignores it.
type Linked struct {
	// Link is the saved link.
	Link *Link
}

// Diagnostics fetches the mod's crashes, failures and slow events.
func (l *Linked) Diagnostics(ctx context.Context, _ string) (*DiagnosticsResponse, error) {
	out := &DiagnosticsResponse{}
	err := l.get(ctx, linkProblemsPath, maxResponseBytes, out)
	out.clean()
	return out, err
}

// Problem fetches one problem in full.
func (l *Linked) Problem(ctx context.Context, id string) (*Problem, error) {
	out := &Problem{}
	err := l.get(ctx, linkProblemsPath+"/"+url.PathEscape(id), maxResponseBytes, out)
	out.clean()
	return out, err
}

// Logs fetches the mod's recent log lines, from one lobby or with one
// substring when they are not empty.
func (l *Linked) Logs(ctx context.Context, _, lobby, grep string) (*LogsResponse, error) {
	out := &LogsResponse{}
	err := l.get(ctx, linkLogsPath+"?"+logsQuery(lobby, grep).Encode(), maxResponseBytes, out)
	out.clean()
	return out, err
}

// Lobbies lists the mod's active lobbies.
func (l *Linked) Lobbies(ctx context.Context, _ string) (*LobbiesResponse, error) {
	out := &LobbiesResponse{}
	return out, l.get(ctx, linkLobbiesPath, maxResponseBytes, out)
}

// Versions lists the mod's published versions.
func (l *Linked) Versions(ctx context.Context) ([]string, error) {
	// Read the releases.
	releases := &Releases{}
	if err := l.get(ctx, linkReleasesPath, maxReleasesBytes, releases); err != nil {
		return nil, err
	}

	// Keep only their versions.
	versions := make([]string, 0, len(releases.GetReleases()))
	for _, release := range releases.GetReleases() {
		versions = append(versions, release.GetVersion())
	}
	return versions, nil
}

// Publish uploads mod with its notes as a prerelease and returns the release
// the service recorded.
func (l *Linked) Publish(ctx context.Context, mod *Mod) (*Release, error) {
	body, err := packUpload(mod)
	if err != nil {
		return nil, err
	}
	release := &Release{}
	return release, l.call(ctx, serviceRequest{
		method:  http.MethodPost,
		path:    linkPublishPath + "?" + url.Values{"notes": {mod.Notes}}.Encode(),
		body:    body,
		limit:   maxResponseBytes,
		timeout: uploadTimeout,
	}, release)
}

// Say posts the mod's line to lobby, or to the only open playtest when lobby
// is empty. It sends the line again when the service cannot be reached, and
// the service posts it once.
func (l *Linked) Say(ctx context.Context, lobby, text string) error {
	// Give every attempt the same transaction.
	body, err := (&PlaytestSay{LobbyId: lobby, Text: text, TransactionId: randomToken()}).MarshalVT()
	if err != nil {
		return err
	}

	// Send the line until the service answers.
	for attempt := 1; ; attempt++ {
		err := l.call(ctx, serviceRequest{
			method: http.MethodPost, path: linkSayPath, body: body, limit: maxResponseBytes, timeout: readTimeout,
		}, &PlaytestSaid{})
		var unreached *url.Error
		if attempt == sayAttempts || !errors.As(err, &unreached) {
			return err
		}
		select {
		case <-ctx.Done():
			return context.Canceled
		//gostyle:timer backoff
		case <-time.After(time.Duration(attempt) * time.Second):
		}
	}
}

// get reads path, whose answer is at most limit bytes, into out.
func (l *Linked) get(ctx context.Context, path string, limit int64, out decoder) error {
	return l.call(ctx, serviceRequest{method: http.MethodGet, path: path, limit: limit, timeout: readTimeout}, out)
}

// call sends request with the link's key. It returns ErrLinkEnded once the
// service refuses the key.
func (l *Linked) call(ctx context.Context, request serviceRequest, out decoder) error {
	// Send the key only to the service that issued it.
	if err := checkOrigin(l.Link.GetOrigin()); err != nil {
		return err
	}
	request.token = l.Link.GetKey()
	err := (&Hyperline{Origin: l.Link.GetOrigin()}).call(ctx, request, out)
	if errors.Is(err, errSignIn) {
		return errors.Wrap(ErrLinkEnded, l.Link.GetSlug())
	}
	return err
}
