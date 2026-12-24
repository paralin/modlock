package sandbox

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/paralin/modlock/boards"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	scorespb "github.com/paralin/modlock/src/wasm/scores"
)

// TestCallService refuses a service the sandbox lacks, so a mod takes its
// no-service path instead of decoding an empty reply, and serves scores:
// it binds the stand-in player, ranks what its boards accept, refuses the
// rest, and reads the kept score back.
func TestCallService(t *testing.T) {
	// Declare one partitioned board and record what the session logs.
	var logged []string
	s := &Sandbox{binder: boards.Binder{Seat: standIn}, config: Config{Events: func(event *control.HostEvent) {
		logged = append(logged, event.GetLog().GetText())
	}}}
	build := &Build{Manifest: &wasm.Manifest{Slug: "trial", Boards: []*scorespb.Board{{
		Name: "trial.time", Unit: scorespb.Board_UNIT_MILLISECONDS, Order: scorespb.Board_ORDER_ASCENDING,
		Keep: scorespb.Board_KEEP_BEST, Partitions: []*scorespb.Partition{{Name: "course", Values: []string{"canyon"}}},
	}, {
		Name: "trial.pairs", Unit: scorespb.Board_UNIT_NUMBER, Order: scorespb.Board_ORDER_DESCENDING,
		Keep: scorespb.Board_KEEP_BEST, TeamSize: 2,
	}}}}
	if err := s.provide("build", build); err != nil {
		t.Fatal(err)
	}
	serve := func(service, method string, payload interface{ MarshalVT() ([]byte, error) }) *wasm.Reply {
		data, _ := payload.MarshalVT()
		request, _ := (&wasm.ServiceCall{Service: service, Method: method, Payload: data}).MarshalVT()
		return s.answer(build, &serviceCalls{}, &wasm.Call{Method: "CallService", Request: request})
	}

	// Refuse a service the sandbox lacks.
	if reply, want := serve("lobby", "setup", &wasm.Empty{}), "this host provides no service lobby"; reply.GetError() != want {
		t.Fatalf("error %q, want %q", reply.GetError(), want)
	}

	// Bind the stand-in player; a bot's slot or a stale generation binds
	// nobody.
	bind := func(conn *scorespb.ScoreConnection) *scorespb.ScoreConnection {
		reply := serve("scores", "Bind", conn)
		answer, bound := &wasm.ServiceReply{}, &scorespb.ScoreConnection{}
		if reply.GetError() != "" || answer.UnmarshalVT(reply.GetResponse()) != nil || bound.UnmarshalVT(answer.GetPayload()) != nil {
			return nil
		}
		return bound
	}
	me := bind(&scorespb.ScoreConnection{Slot: 0, SteamId: player.GetSteamId(), Generation: player.GetGeneration()})
	if me == nil || len(me.GetProof()) != 64 {
		t.Fatalf("bound %v, want a 64-character proof", me)
	}
	if bind(&scorespb.ScoreConnection{Slot: 3}) != nil || bind(&scorespb.ScoreConnection{Slot: 0, SteamId: player.GetSteamId(), Generation: 2}) != nil {
		t.Fatal("a bot's slot or a stale generation was bound")
	}

	// Rank a score its board accepts, keep the better of two, and refuse an
	// undeclared board, an undeclared course and a forged proof.
	canyon := map[string]string{"course": "canyon"}
	for _, value := range []int64{41250, 39800, 40100} {
		report := &scorespb.ScoreReport{Board: "trial.time", Player: 0, Value: value, Partition: canyon, Key: "run" + strconv.FormatInt(value, 10), Connection: me}
		if reply := serve("scores", "Report", report); reply.GetError() != "" {
			t.Fatalf("report refused: %s", reply.GetError())
		}
	}
	if want := "score trial.time [course=canyon]: player 0 41250"; !slices.Contains(logged, want) {
		t.Fatalf("logged %q, want %q", logged, want)
	}
	if reply := serve("scores", "Report", &scorespb.ScoreReport{Board: "trial.laps", Partition: canyon, Connection: me}); reply.GetError() == "" {
		t.Fatal("an undeclared board was accepted")
	}
	if reply := serve("scores", "Report", &scorespb.ScoreReport{Board: "trial.time", Partition: map[string]string{"course": "mesa"}, Connection: me}); reply.GetError() == "" {
		t.Fatal("an undeclared course was accepted")
	}
	forged := me.CloneVT()
	forged.Proof = strings.Repeat("0", 64)
	if reply := serve("scores", "Report", &scorespb.ScoreReport{Board: "trial.time", Partition: canyon, Connection: forged}); reply.GetError() == "" {
		t.Fatal("a forged proof was accepted")
	}

	// A team board refuses a score without its teammate, and a bot, which
	// binds no connection, cannot be one.
	pair := []*scorespb.Teammate{{Player: 3}}
	if reply := serve("scores", "Report", &scorespb.ScoreReport{Board: "trial.pairs", Player: 0, Value: 12, Connection: me}); reply.GetError() == "" {
		t.Fatal("a team score without its teammate was accepted")
	}
	if reply := serve("scores", "Report", &scorespb.ScoreReport{Board: "trial.pairs", Player: 0, Value: 12, Connection: me, Teammates: pair}); reply.GetError() == "" {
		t.Fatal("a team score with an unbound teammate was accepted")
	}
	if reply := serve("scores", "Read", &scorespb.BoardQuery{Board: "trial.pairs", Teammates: pair}); reply.GetError() == "" {
		t.Fatal("a read with a teammate but no player was accepted")
	}

	// Read back the kept score, with the player's own row, naming the live
	// connection as a read does, without its proof.
	live := &scorespb.ScoreConnection{Slot: me.GetSlot(), SteamId: me.GetSteamId(), Generation: me.GetGeneration()}
	reply := serve("scores", "Read", &scorespb.BoardQuery{Board: "trial.time", Partition: canyon, Player: new(int32(0)), Connection: live})
	answer := &wasm.ServiceReply{}
	page := &scorespb.BoardPage{}
	if reply.GetError() != "" || answer.UnmarshalVT(reply.GetResponse()) != nil || page.UnmarshalVT(answer.GetPayload()) != nil {
		t.Fatalf("read %v", reply)
	}
	if len(page.GetRows()) != 1 || page.GetRows()[0].GetValue() != 39800 || page.GetRows()[0].GetCount() != 3 ||
		page.GetRows()[0].GetName() != "Player" || page.GetPlayer().GetRank() != 1 {
		t.Fatalf("page %v, want the player first at 39800 after 3 runs", page)
	}
}
