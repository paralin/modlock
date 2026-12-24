package dist

import (
	"context"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/pkg/errors"
	"golang.org/x/mod/semver"
)

// latestURL redirects to the page of the newest release, whose path ends in
// its tag. Unlike the GitHub API, it has no rate limit.
const latestURL = "https://github.com/paralin/modlock/releases/latest"

const (
	// checkEvery is how long a cached answer to Latest stays fresh.
	checkEvery = 24 * time.Hour
	// checkTimeout bounds one refresh, so a slow network never holds a command.
	checkTimeout = 5 * time.Second
)

// Channel names the line of builds modlock update follows.
type Channel string

const (
	// StableChannel follows the releases, such as v0.1.9.
	StableChannel Channel = "stable"
	// MasterChannel follows the master branch: the build of its newest commit.
	MasterChannel Channel = "master"
)

// ParseChannel returns the channel named name.
func ParseChannel(name string) (Channel, error) {
	switch channel := Channel(name); channel {
	case StableChannel, MasterChannel:
		return channel, nil
	}
	return "", errors.Errorf("%q is not a channel; choose %s or %s", name, StableChannel, MasterChannel)
}

// Latest returns the version of the channel's newest build.
func (c Channel) Latest(ctx context.Context) (string, error) {
	// The master prerelease names its own build.
	if c == MasterChannel {
		return LatestMaster(ctx)
	}

	// Ask for the newest release without following its redirect.
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, latestURL, nil)
	if err != nil {
		return "", errors.Wrap(err, "find the latest release")
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := client.Do(request)
	if err != nil {
		return "", errors.Wrap(err, "find the latest release")
	}
	_ = response.Body.Close()

	// Read the tag from the address it redirects to.
	tag := path.Base(response.Header.Get("Location"))
	if !Released(tag) {
		return "", errors.Errorf("find the latest release: %s answered %s without a release tag", latestURL, response.Status)
	}
	return tag, nil
}

// News reports whether latest, the channel's newest build, should replace
// current. A release replaces only an older release. A build of master
// replaces any other published version, since master has no order to read
// from a version. A development build is never replaced.
func (c Channel) News(latest, current string) bool {
	if c == MasterChannel {
		return Master(latest) && Published(current) && latest != current
	}
	return Released(latest) && Released(current) && semver.Compare(latest, current) > 0
}

// Check calls found with the channel's newest build when it should replace
// current. It answers at once from the user cache, which holds the newest
// version and, as its modification time, when it was learned. When that is
// older than a day it also asks GitHub in the background and calls found
// again if the fresh answer is later still. found runs at most twice, on any
// goroutine, and never after ctx ends. Every failure is dropped: the check
// must never slow or fail the command that runs it.
func (c Channel) Check(ctx context.Context, current string, found func(latest string)) {
	// Answer from the cache.
	path, err := c.cache()
	if err != nil || !Published(current) {
		return
	}
	data, _ := os.ReadFile(path) // a missing answer is no news
	cached := strings.TrimSpace(string(data))
	if c.News(cached, current) {
		found(cached)
	}

	// Refresh a stale answer in the background.
	if info, err := os.Stat(path); err == nil && time.Since(info.ModTime()) < checkEvery {
		return
	}
	go func() {
		// Ask for the newest build, and keep the answer for a day.
		refresh, cancel := context.WithTimeout(ctx, checkTimeout)
		defer cancel()
		latest, err := c.Latest(refresh)
		if err != nil {
			return
		}
		c.Remember(latest)

		// Report it when it is news.
		if ctx.Err() == nil && latest != cached && c.News(latest, current) {
			found(latest)
		}
	}()
}

// Remember caches latest as the channel's newest build, learned now.
func (c Channel) Remember(latest string) {
	if path, err := c.cache(); err == nil {
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		_ = os.WriteFile(path, []byte(latest+"\n"), 0o644)
	}
}

// cache returns the path to the file caching the channel's latest version.
func (c Channel) cache() (string, error) {
	if c == MasterChannel {
		return Cache("latest-master")
	}
	return Cache("latest")
}
