package sandbox

import (
	"time"

	"github.com/paralin/modlock/boards"
	"github.com/paralin/modlock/src/wasm"
	scorespb "github.com/paralin/modlock/src/wasm/scores"
)

// scores answers the scores service as a host without a backend: Bind
// vouches for the stand-in player, Report and Match rank scores on the mod's
// boards for the session, and Read pages them back, by the rules a published
// board keeps. Each report is logged, and a refused call is logged with why,
// so the mod's author sees both.
func (s *Sandbox) scores(manifest *wasm.Manifest, call *wasm.ServiceCall) *wasm.Reply {
	// Bind answers at once with the connection's proof.
	mod := manifest.GetSlug()
	var response []byte
	if call.GetMethod() == "Bind" {
		conn := &scorespb.ScoreConnection{}
		if err := conn.UnmarshalVT(call.GetPayload()); err != nil {
			return s.refuse(mod, "the score connection is malformed")
		}
		bound, err := s.binder.Bind(conn)
		if err != nil {
			return s.refuse(mod, err.Error())
		}
		response, _ = bound.MarshalVT()
	} else {
		// Rank or read on the mod's own boards.
		local := s.boards[mod]
		if local == nil {
			local = boards.NewLocal()
			if s.boards == nil {
				s.boards = map[string]*boards.Local{}
			}
			s.boards[mod] = local
		}
		reply, line, err := boards.Answer(local, manifest, &s.binder, standInName, call.GetMethod(), call.GetPayload(), time.Now())
		if err != nil {
			return s.refuse(mod, err.Error())
		}
		if line != "" {
			s.log(mod, line)
		}
		response = reply
	}
	reply, _ := (&wasm.ServiceReply{Payload: response}).MarshalVT()
	return &wasm.Reply{Response: reply}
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

// refuse logs and fails a scores call.
func (s *Sandbox) refuse(mod, text string) *wasm.Reply {
	s.log(mod, text)
	return &wasm.Reply{Error: text}
}
