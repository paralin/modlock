package session

import (
	"maps"
	"net"
	"net/http"
	"sync"

	"github.com/paralin/modlock/devmount"
	"github.com/paralin/modlock/session/mount"
	"github.com/paralin/modlock/src/wasm/ui"
	"github.com/pkg/errors"
)

// Served is a player's interfaces and content, started by StartInterface. A
// nil Served serves nothing.
type Served struct {
	config Interface
	// mounted is the package in the game, or nil when none mounted.
	mounted *mount.Mount
	// server serves the screen, or is nil when it does not.
	server *http.Server
	// stop is Stop's work, which runs once, so a second call never removes a
	// block a later session wrote.
	stop sync.Once
	// mu guards addons.
	mu sync.Mutex
	// addons holds the content addon each mod's layouts load from, by mod.
	addons map[string]string
}

// StartInterface mounts the renderer and the mods' content in the game and
// serves the screen to the relay page. Each part is optional: a game that
// cannot take the package or another program on the address reports a
// failure and leaves the session running. Start it before the server and the
// game, which load the package only when they start.
func StartInterface(config Interface) *Served {
	// Mount the renderer and the content, so the game draws the screen and
	// the server and the game load the mods' resources.
	served := &Served{config: config, addons: ContentAddons(config.Content)}
	mounted, err := mount.New(config.GameDir, config.Renderer, config.bridge(), config.Content)
	if err != nil {
		config.fail(errors.Wrap(err, "the game shows no mod interfaces or content"))
	}
	served.mounted = mounted
	if config.Address == "" {
		return served
	}

	// Serve the screen. Without it the renderer has nothing to draw.
	listener, err := net.Listen("tcp", config.Address)
	if err != nil {
		config.fail(errors.Wrap(err, "mod interfaces are off"))
		return served
	}
	served.server = &http.Server{Handler: NewRelay(config.Relay, served.screen)}
	go func() { _ = served.server.Serve(listener) }()
	return served
}

// AddContent carries the content of the mod rebuilt at mod into the mounted
// package, so the server and a running game load its changed addon without a
// restart. It reports a failure, and runs one call at a time.
func (s *Served) AddContent(mod string) {
	if s == nil {
		return
	}

	// Read the rebuilt content; there is nothing to add without a package.
	content, err := ReadContent([]string{mod})
	switch {
	case err != nil:
		s.config.fail(errors.Wrap(err, "the game keeps the mod's earlier content"))
		return
	case len(content) == 0:
		return
	case s.mounted == nil:
		s.config.fail(errors.New("the game has no mod package to add the changed content to; restart the session to load it"))
		return
	}

	// Add it to the package, then point the mod's trees at its new addon.
	if err := s.mounted.Add(content); err != nil {
		s.config.fail(errors.Wrap(err, "the game keeps the mod's earlier content"))
		return
	}
	s.mu.Lock()
	maps.Copy(s.addons, ContentAddons(content))
	s.mu.Unlock()
}

// screen returns the player's screen with each tree naming the content addon
// its mod's layouts load from, so the renderer resolves a layout to the
// content this session mounted. Config.Screen builds the trees afresh on each
// call, so setting their addons changes no other reader's.
func (s *Served) screen() (*ui.Screen, <-chan struct{}) {
	// Name each tree's addon under the lock that guards addons.
	screen, changed := s.config.Screen()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, tree := range screen.GetTrees() {
		tree.Addon = s.addons[tree.GetMod()]
	}
	return screen, changed
}

// Stop stops serving the screen and unmounts the package. A block left in
// gameinfo.gi outranks every package the game loads after the session, so it
// reports a failure to remove it. A later call returns once the first has
// finished.
func (s *Served) Stop() {
	if s == nil {
		return
	}
	s.stop.Do(func() {
		// Stop serving the screen.
		if s.server != nil {
			_ = s.server.Close()
		}

		// Unmount the package, if one was mounted.
		if s.mounted == nil {
			return
		}
		if err := s.mounted.Close(); err != nil {
			s.config.fail(errors.Wrapf(err, "remove the %s block from gameinfo.gi; the next session replaces it", devmount.Name))
		}
	})
}
