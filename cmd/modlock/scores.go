package main

import (
	"context"
	"sync"
	"time"

	"github.com/paralin/modlock/boards"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// localScores ranks the scores of a local server's mods on this computer,
// for the session, by the rules a published board keeps, so a mod's author
// can post a board entry and read it back with no backend. The host binds
// each player's connection and checks it before it forwards a call, so
// these answers trust the connections they are given. A session that
// forwards services to an origin sends scores there instead.
type localScores struct {
	out *output.Printer
	// mods are the mods that declare boards, by slug.
	mods map[string]*scoresMod
	// mu guards names.
	mu sync.Mutex
	// names are the names of the players who joined, by SteamID64. A name
	// stays after its player leaves, since their scores stay on the board.
	names map[uint64]string
}

// scoresMod is one mod's declared boards and the scores ranked on them.
type scoresMod struct {
	manifest *wasm.Manifest
	local    *boards.Local
}

// newLocalScores returns the local scores service of the mods built at dirs
// that declare boards, or of none when forward names an origin.
func newLocalScores(out *output.Printer, dirs []string, forward string) (*localScores, error) {
	local := &localScores{out: out, mods: map[string]*scoresMod{}, names: map[uint64]string{}}
	if forward != "" {
		return local, nil
	}
	for _, dir := range dirs {
		manifest, err := project.ReadManifest(dir)
		if err != nil {
			return nil, err
		}
		if len(manifest.GetBoards()) == 0 {
			continue
		}
		slug := manifest.GetSlug()
		local.mods[slug] = &scoresMod{manifest: manifest, local: boards.NewLocal()}
		out.Mark(output.Detail, slug+": service scores: boards ranked on this computer for the session")
	}
	return local, nil
}

// declares reports whether the mod slug ranks its scores here.
func (l *localScores) declares(slug string) bool {
	return l.mods[slug] != nil
}

// follow notes the names of the players who join, then passes event to
// events.
func (l *localScores) follow(events func(*control.HostEvent)) func(*control.HostEvent) {
	return func(event *control.HostEvent) {
		if joined := event.GetJoined(); joined != nil && joined.GetSteamId() != 0 {
			l.mu.Lock()
			l.names[joined.GetSteamId()] = joined.GetName()
			l.mu.Unlock()
		}
		events(event)
	}
}

// name returns the name the player with steamID joined under, or empty.
func (l *localScores) name(steamID uint64) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.names[steamID]
}

// answer answers the scores calls of the mods that rank here, printing what
// each report ranked, and passes every other forwarded call to next, which
// may be nil.
func (l *localScores) answer(next func(context.Context, *control.ServiceCall) ([]byte, error)) func(context.Context, *control.ServiceCall) ([]byte, error) {
	return func(ctx context.Context, call *control.ServiceCall) ([]byte, error) {
		// Pass on a call this session does not rank.
		mod := l.mods[call.GetMod()]
		if mod == nil || call.GetService() != boards.Service {
			if next == nil {
				return nil, errors.New("this session forwards no services")
			}
			return next(ctx, call)
		}

		// Rank or read on the mod's boards, and say what a report ranked.
		reply, line, err := boards.Answer(mod.local, mod.manifest, nil, l.name, call.GetMethod(), call.GetPayload(), time.Now())
		switch {
		case err != nil:
			l.out.Mark(output.Warning, call.GetMod()+": "+err.Error())
		case line != "":
			l.out.Mark(output.Detail, call.GetMod()+": "+line)
		}
		return reply, err
	}
}
