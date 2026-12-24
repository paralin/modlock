package session

import (
	"net"
	"net/url"
	"path"
	"strings"
	"testing/fstest"

	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/src/host_app/control"
)

// Interface configures serving a player's mod interfaces and content to
// their game.
type Interface struct {
	// Address is the loopback address the relay page reads from, or empty to
	// serve no interfaces.
	Address string
	// Relay is the relay page's origin.
	Relay string
	// Renderer is the built renderer; nil leaves the game without it, so the
	// interfaces show only in the browser preview.
	Renderer *Renderer
	// Content is the mods' content addons the game loads, as ReadContent
	// returns them.
	Content fstest.MapFS
	// GameDir is the Deadlock installation the renderer mounts in.
	GameDir string
	// Screen is the player's screen.
	Screen ScreenSource
	// Events receives a failure that turns part of the interfaces off.
	Events func(*control.HostEvent)
}

// ContentAddons returns the content addon of each mod whose layouts content
// carries, by mod: the directory under panorama/layout/ named for the mod's
// slug and the digest of its content. Content built from one build of each mod
// names one addon per mod.
func ContentAddons(content fstest.MapFS) map[string]string {
	// Read each addon's directory name.
	addons := make(map[string]string)
	layouts := path.Join(check.ContentDir, "layout") + "/"
	for name := range content {
		rest, ok := strings.CutPrefix(name, layouts)
		if !ok {
			continue
		}
		addon, _, _ := strings.Cut(rest, "/")
		if slug, ok := check.AddonSlug(addon); ok {
			addons[slug] = addon
		}
	}
	return addons
}

// bridge returns the URL of the relay page that reads the screen from
// Address, or empty when no screen is served. The page takes the port in its
// query, so the renderer reaches a server on any port.
func (c Interface) bridge() string {
	_, port, err := net.SplitHostPort(c.Address)
	if err != nil {
		return ""
	}
	return c.Relay + BridgePath + "?" + url.Values{"port": {port}}.Encode()
}

// fail reports err as a failure event.
func (c Interface) fail(err error) {
	c.Events(failedEvent(err))
}

// failedEvent returns the event that reports err as a failure.
func failedEvent(err error) *control.HostEvent {
	return &control.HostEvent{Body: &control.HostEvent_Failed{Failed: &control.ModFailed{Error: err.Error()}}}
}
