// Package preview serves the page modlock dev opens beside a running mod: it
// draws every screen the mods show the local player with the game's own
// drawing on a browser stand-in for Panorama, says what the build and the mods
// are doing, and passes the page's presses and chat commands to the mods as
// that player's input. It serves the built mod's layouts as XML and its style
// sheets as CSS, so the page draws a mod's own layouts and sheets too, and the
// game's own faces from the local install, so text wraps as in the game.
package preview

import (
	"context"
	"io/fs"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aperturerobotics/go-websocket"
	"github.com/paralin/modlock/check"
	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/session"
	"github.com/paralin/modlock/source2/panorama"
	"github.com/paralin/modlock/source2/resource"
)

// logLines is how many of a mod's last log lines a stop carries.
const logLines = 20

// frameGap is the least time between two messages on one socket, so a mod
// that changes its interface every frame sends the page its newest screen
// instead of a queue of them.
const frameGap = 50 * time.Millisecond

// Input passes one of the page's inputs to the mods and returns a line for
// the creator when no mod received it, or empty.
type Input func(ctx context.Context, in *cli.Input) string

// Page tracks CLI events and serves the UI preview app at /. A WebSocket at
// /socket streams cli.Preview state to the browser and receives cli.Input
// messages. GET /layout/<mod>/<path> serves built layout sources, and
// GET /fonts/fonts.css serves font definitions. Restricted to loopback requests.
type Page struct {
	// files serves the page's files.
	files http.Handler
	// built is the built mod, whose content addon holds its layouts.
	built fs.FS
	// input passes the page's input to the mods.
	input Input
	// screens keeps the local player's screen.
	screens *session.Screens
	// watch is true when the mod rebuilds on each save.
	watch bool
	// fonts serves the game's faces, or faces sized to match them.
	fonts *fonts

	// mu guards the fields below.
	mu sync.Mutex
	// logs holds each mod's last log lines since it started.
	logs map[string][]string
	// state is what the build and the mods are doing; its screen stays empty,
	// and Observe replaces it whole.
	state *cli.Preview
	// changed is closed and replaced whenever state changes.
	changed chan struct{}
}

// New returns a page serving the files in dir and the layouts of the mod
// built in built, and passing input to the mods, for a mod that rebuilds on
// each save when watch is true. It shows the first player who joins, the
// stand-in player in the sandbox.
func New(dir, built string, watch bool, input Input) *Page {
	return &Page{
		files:   http.FileServer(http.Dir(dir)),
		built:   os.DirFS(built),
		input:   input,
		screens: session.NewScreens(0),
		watch:   watch,
		fonts:   newFonts(),
		logs:    make(map[string][]string),
		state:   &cli.Preview{},
		changed: make(chan struct{}),
	}
}

// Observe handles a CLI event (build lifecycle, mod lifecycle, or player screen
// update).
func (p *Page) Observe(event *cli.Event) {
	// Keep the player's screen.
	host := event.GetHost()
	if host != nil {
		p.screens.Handle(host)
	}

	// Keep each mod's last log lines, and move to the state the event
	// reports.
	p.mu.Lock()
	defer p.mu.Unlock()
	next := &cli.Preview{}
	switch {
	case host.GetLog() != nil:
		mod := host.GetLog().GetMod()
		p.logs[mod] = append(p.logs[mod], host.GetLog().GetText())
		if len(p.logs[mod]) > logLines {
			p.logs[mod] = p.logs[mod][1:]
		}
		return
	case event.GetBuilding() != nil:
		next.State = &cli.Preview_Building{Building: event.GetBuilding()}
	case event.GetBuilt() != nil && !event.GetBuilt().GetOk():
		next.State = &cli.Preview_Failed{Failed: event.GetBuilt()}
	case event.GetBuilt() != nil:
		next.State = &cli.Preview_Running{Running: &cli.Running{}}
	case host.GetStarted() != nil:
		delete(p.logs, host.GetStarted().GetMod())
		next.State = &cli.Preview_Running{Running: &cli.Running{}}
	case host.GetFailed() != nil:
		failed := host.GetFailed()
		next.State = &cli.Preview_Stopped{Stopped: &cli.Stopped{Failed: failed, Log: slices.Clone(p.logs[failed.GetMod()])}}
	default:
		return
	}
	p.state = next
	close(p.changed)
	p.changed = make(chan struct{})
}

// ServeHTTP serves the page and its socket.
func (p *Page) ServeHTTP(w http.ResponseWriter, request *http.Request) {
	// Serve only this computer's own pages.
	if !session.Loopback(request) || !session.SameOrigin(request) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	w.Header().Set("Cache-Control", "no-store")

	// Serve the socket, the built mod's sources and faces, and the page.
	if request.URL.Path == "/socket" {
		p.connect(w, request)
		return
	}
	if request.Method != http.MethodGet {
		http.NotFound(w, request)
		return
	}
	kind, name, _ := strings.Cut(strings.TrimPrefix(request.URL.Path, "/"), "/")
	switch kind {
	case "layout":
		p.layout(w, name)
	case "styles":
		p.include(w, name, styleSheet)
	case "scripts":
		p.include(w, name, script)
	case "fonts":
		p.fonts.serve(w, request, name)
	default:
		p.files.ServeHTTP(w, request)
	}
}

// layout answers with the source of the built layout that name, <mod>/<path>,
// names, read from the mod's content addon on each request so a rebuild
// shows at once. mod is the mod's slug or its whole addon name, slug and
// digest, as a game path to the layout names it.
func (p *Page) layout(w http.ResponseWriter, name string) {
	// Refuse a name that is not one mod's layout.
	mod, file, _ := strings.Cut(name, "/")
	compiled, ok := panorama.Compiled(file)
	if !ok || !fs.ValidPath(compiled) || mod == "" || strings.Contains(mod, "/") {
		http.NotFound(w, nil)
		return
	}

	// Find the layout in the addon of the mod's build; a slug names one mod,
	// and its addon is the slug and a digest.
	kind := path.Join(check.ContentDir, "layout")
	addons, _ := fs.ReadDir(p.built, kind)
	for _, addon := range addons {
		slug, _ := check.AddonSlug(addon.Name())
		if !addon.IsDir() || (addon.Name() != mod && slug != mod) {
			continue
		}
		if data, err := fs.ReadFile(p.built, path.Join(kind, addon.Name(), compiled)); err == nil {
			writeSource(w, "application/xml", panorama.Decompile, data)
			return
		}
	}
	http.Error(w, "the mod's build has no layout "+file, http.StatusNotFound)
}

// include is a kind of file that a loaded layout includes by <addon>/<path>,
// so the page styles and runs a layout as the game does.
type include struct {
	// name says what the file is.
	name string
	// dir holds the files in the build's content.
	dir string
	// ext is the source's extension.
	ext string
	// mime is the source's content type.
	mime string
	// decompile returns the source of a built file.
	decompile func(compiled []byte) (string, error)
}

// styleSheet includes a style sheet.
var styleSheet = include{"style sheet", "styles", ".css", "text/css", panorama.DecompileStyle}

// script includes a script, whose data block is its source.
var script = include{"script", "scripts", ".js", "text/javascript", func(compiled []byte) (string, error) {
	source, err := resource.ReadBlock(compiled, "DATA")
	return string(source), err
}}

// include answers with the source of the built file of kind that name names.
func (p *Page) include(w http.ResponseWriter, name string, kind include) {
	// Refuse a name outside an addon or of another kind.
	compiled, ok := panorama.Compiled(name)
	if !ok || path.Ext(name) != kind.ext || !fs.ValidPath(compiled) || !strings.Contains(compiled, "/") {
		http.NotFound(w, nil)
		return
	}

	// Answer with the file as its source reads.
	data, err := fs.ReadFile(p.built, path.Join(check.ContentDir, kind.dir, compiled))
	if err != nil {
		http.Error(w, "the mod's build has no "+kind.name+" "+name, http.StatusNotFound)
		return
	}
	writeSource(w, kind.mime, kind.decompile, data)
}

// writeSource answers with the source that decompile returns for compiled.
func writeSource(w http.ResponseWriter, mime string, decompile func([]byte) (string, error), compiled []byte) {
	// Answer why a file is not readable.
	source, err := decompile(compiled)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Answer with the source.
	w.Header().Set("Content-Type", mime+"; charset=utf-8")
	_, _ = w.Write([]byte(source))
}

// current returns the page's state with the player's screen, and channels
// that close when the state or the screen changes.
func (p *Page) current() (*cli.Preview, <-chan struct{}, <-chan struct{}) {
	// Observe replaces the state whole, so its parts are safe to share.
	p.mu.Lock()
	state, changed := p.state, p.changed
	p.mu.Unlock()
	screen, drawn := p.screens.Screen()
	return &cli.Preview{State: state.State, Screen: screen, Watch: p.watch}, changed, drawn
}

// connect speaks with one page until it goes away: it sends the page's state,
// then each changed state, and passes each input the page sends to the mods,
// answering in the state that follows.
func (p *Page) connect(w http.ResponseWriter, request *http.Request) {
	// Open the socket.
	conn, err := websocket.Accept(w, request, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()

	// Pass the page's input to the mods, keeping the newest answer for its
	// next state, until the page goes away.
	answers := make(chan string, 1)
	go func() {
		defer cancel()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			in := &cli.Input{}
			if in.UnmarshalJSON(data) != nil {
				continue
			}
			answer := p.input(ctx, in)
			select {
			case <-answers:
			default:
			}
			answers <- answer
		}
	}()

	// Send each state with the answer to the last input.
	note := ""
	for {
		preview, changed, drawn := p.current()
		preview.Note = note
		data, err := preview.MarshalJSON()
		if err != nil || conn.Write(ctx, websocket.MessageText, data) != nil {
			return
		}

		// Wait for a change. An answer belongs to the state it was given in.
		select {
		case <-changed:
			note = ""
			select {
			case <-answers:
			default:
			}
		case <-drawn:
		case note = <-answers:
		case <-ctx.Done():
			return
		}

		// Let the page draw before the next message.
		select {
		//gostyle:timer deadline
		case <-time.After(frameGap):
		case <-ctx.Done():
			return
		}
	}
}

var _ http.Handler = (*Page)(nil)
