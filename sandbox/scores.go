package sandbox

import (
	"time"

	"github.com/paralin/modlock/boards"
	"github.com/paralin/modlock/src/wasm"
	scorespb "github.com/paralin/modlock/src/wasm/scores"
	"github.com/pkg/errors"
)

// scores answers the scores service as a host without a backend: Bind
// vouches for the stand-in player, Report and Match rank scores on the mod's
// boards for the session, and Read pages them back, by the rules a published
// board keeps. Each report is logged, so the mod's author sees it.
func (s *Sandbox) scores(manifest *wasm.Manifest, call *wasm.ServiceCall) ([]byte, error) {
	// Bind answers at once with the connection's proof.
	if call.GetMethod() == "Bind" {
		conn := &scorespb.ScoreConnection{}
		if conn.UnmarshalVT(call.GetPayload()) != nil {
			return nil, errors.New("the score connection is malformed")
		}
		bound, err := s.binder.Bind(conn)
		if err != nil {
			return nil, err
		}
		return bound.MarshalVT()
	}

	// Rank or read on the mod's own boards.
	mod := manifest.GetSlug()
	if s.boards == nil {
		s.boards = map[string]*boards.Local{}
	}
	if s.boards[mod] == nil {
		s.boards[mod] = boards.NewLocal()
	}
	reply, line, err := boards.Answer(s.boards[mod], manifest, &s.binder, standInName, call.GetMethod(), call.GetPayload(), time.Now())
	if err == nil && line != "" {
		s.log(mod, line)
	}
	return reply, err
}

// standIn names the stand-in player's connection when slot holds it. Bots
// have no Steam account, so no score binds them.
func standIn(slot int32) (uint64, uint32, bool) {
	return player.GetSteamId(), player.GetGeneration(), slot == player.GetPlayer()
}

// standInName names the stand-in player on a board.
func standInName(steamID uint64) string {
	if steamID == player.GetSteamId() {
		return player.GetName()
	}
	return ""
}
