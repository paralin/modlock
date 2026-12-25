package mod

import (
	"testing"

	"github.com/paralin/modlock/src/wasm"
)

// serveScores records the calls the scores service starts, and returns what
// ends the last one.
func serveScores(h *testHost) (started *[]*wasm.StartServiceCallRequest, end func(reply message, refusal string)) {
	started = &[]*wasm.StartServiceCallRequest{}
	h.methods["StartServiceCall"] = func(data []byte) (message, error) {
		request := &wasm.StartServiceCallRequest{}
		*started = append(*started, request)
		return &wasm.ServiceCallStarted{Call: uint64(len(*started))}, request.UnmarshalVT(data)
	}
	return started, func(reply message, refusal string) {
		event := &ServiceRepliedEvent{Call: uint64(len(*started)), Error: refusal}
		if refusal != "" {
			event.Failure = ServiceFailureUnavailable
		} else {
			event.Payload, _ = reply.MarshalVT()
		}
		_ = registered.ServiceReplied(event)
	}
}

// TestBindScorePlayer enrolls the connection that is live now, and refuses
// nobody.
func TestBindScorePlayer(t *testing.T) {
	h := useHost(t)
	if _, err := BindScorePlayer(nil); err == nil {
		t.Fatal("enrolled nobody")
	}
	h.methods["CallService"] = func(data []byte) (message, error) {
		request := &wasm.ServiceCall{}
		if err := request.UnmarshalVT(data); err != nil {
			return nil, err
		}
		return &wasm.ServiceReply{Payload: request.GetPayload()}, nil
	}
	bound, err := BindScorePlayer(&Connection{Player: 3, SteamId: 7, Generation: 9})
	if err != nil || bound.GetSlot() != 3 || bound.GetSteamId() != 7 || bound.GetGeneration() != 9 {
		t.Fatalf("enrolled %v, %v", bound, err)
	}
}

// TestReportScore names the enrolled player in what it sends and leaves the
// mod's report as it was.
func TestReportScore(t *testing.T) {
	// Report a score, which the service refuses.
	h := useHost(t)
	started, end := serveScores(h)
	report := &ScoreReport{Board: "arena"}
	var refused error
	ReportScore(&ScoreConnection{Slot: 3, Generation: 9}, report, func(err error) { refused = err })
	sent := &ScoreReport{}
	if err := sent.UnmarshalVT((*started)[0].GetPayload()); err != nil {
		t.Fatal(err)
	}
	if sent.GetBoard() != "arena" || sent.GetPlayer() != 3 || sent.GetConnection().GetGeneration() != 9 {
		t.Fatalf("sent %v", sent)
	}
	if !report.EqualVT(&ScoreReport{Board: "arena"}) {
		t.Fatalf("the mod's report became %v", report)
	}
	end(nil, "no such board")
	if refused == nil || refused.Error() != "no such board" {
		t.Fatalf("the refusal arrived as %v", refused)
	}
}

// TestReadBoard decodes the page for the viewer it names, and passes on a
// refusal.
func TestReadBoard(t *testing.T) {
	// Read a page as a viewer.
	h := useHost(t)
	started, end := serveScores(h)
	var page *BoardPage
	var failed error
	done := func(read *BoardPage, err error) { page, failed = read, err }
	query := &BoardQuery{Board: "arena"}
	ReadBoard(query, &Connection{Player: 3, Generation: 9}, done)
	sent := &BoardQuery{}
	if err := sent.UnmarshalVT((*started)[0].GetPayload()); err != nil {
		t.Fatal(err)
	}
	if sent.GetPlayer() != 3 || sent.GetConnection().GetGeneration() != 9 || !query.EqualVT(&BoardQuery{Board: "arena"}) {
		t.Fatalf("sent %v for %v", sent, query)
	}
	end(&BoardPage{}, "")
	if page == nil || failed != nil {
		t.Fatalf("read %v, %v", page, failed)
	}

	// Read one the service refuses.
	ReadBoard(query, nil, done)
	end(nil, "no such board")
	if page != nil || failed == nil {
		t.Fatalf("read %v, %v", page, failed)
	}
}
