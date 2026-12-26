package mod

import (
	"errors"
	"testing"
	"time"

	persistpb "github.com/paralin/modlock/src/wasm/persist"
)

// TestPersistAnswers decodes what the service answers a read and an update, an
// empty record for one never written, and passes on a refusal.
func TestPersistAnswers(t *testing.T) {
	// Answer each call with the next reply.
	useHost(t)
	report(&Connection{Player: 2, SteamId: 7, Generation: 7})
	var reply []byte
	var refusal error
	callPersist = func(_, _ string, _ []byte, _ time.Duration, done func([]byte, error)) { done(reply, refusal) }
	t.Cleanup(func() { callPersist = CallServiceLater })
	var record *PersistRecord
	var repeated bool
	var failed error
	get := func() {
		PlayerOf(2).GetRecord("stats", func(got *PersistRecord, err error) { record, failed = got, err })
	}
	update := func() {
		PlayerOf(2).UpdateRecord("stats", []*PersistOp{PersistMax("best", 3)}, "", func(got *PersistRecord, again bool, err error) {
			record, repeated, failed = got, again, err
		})
	}

	// Neither ever wrote the record.
	if get(); record == nil || failed != nil {
		t.Fatalf("read %v, %v", record, failed)
	}
	record = nil
	if update(); record == nil || repeated || failed != nil {
		t.Fatalf("updated %v, %v, %v", record, repeated, failed)
	}

	// The host took the update before.
	reply, _ = (&persistpb.UpdateReply{Repeated: true}).MarshalVT()
	if update(); !repeated || failed != nil {
		t.Fatalf("a repeated update gave %v, %v", repeated, failed)
	}

	// A reply that does not decode fails, as a refusal does.
	reply = []byte{0xff}
	if get(); record != nil || failed == nil {
		t.Fatalf("read %v, %v from a broken reply", record, failed)
	}
	if update(); record != nil || failed == nil {
		t.Fatalf("updated %v, %v from a broken reply", record, failed)
	}
	refusal = errors.New("no such record type")
	if get(); !errors.Is(failed, refusal) {
		t.Fatalf("a refused read gave %v", failed)
	}
	if update(); !errors.Is(failed, refusal) {
		t.Fatalf("a refused update gave %v", failed)
	}
}

// TestPersistRefusesLeftPlayer refuses a persist call for a Player kept
// after its player left, before anything is sent, once another player holds
// the slot, and sends a live Player's connection generation so the host can
// check it too.
func TestPersistRefusesLeftPlayer(t *testing.T) {
	// Keep the calls the persist service would start.
	useHost(t)
	t.Cleanup(func() { callPersist = CallServiceLater })
	var sent []*persistpb.UpdateRequest
	var gets []*persistpb.GetRequest
	callPersist = func(service, method string, payload []byte, _ time.Duration, _ func([]byte, error)) {
		switch method {
		case "Update":
			request := &persistpb.UpdateRequest{}
			_ = request.UnmarshalVT(payload)
			sent = append(sent, request)
		case "Get":
			request := &persistpb.GetRequest{}
			_ = request.UnmarshalVT(payload)
			gets = append(gets, request)
		}
	}
	won := []*PersistOp{PersistAdd("roundsWon", 1)}

	// A player in slot 2 wins; the update names their connection.
	report(&Connection{Player: 2, SteamId: 76561197960265728, Generation: 7})
	kept := PlayerOf(2)
	kept.UpdateRecord("stats", won, "round-1", nil)
	if len(sent) != 1 || sent[0].GetPlayer() != 2 || sent[0].GetGeneration() != 7 {
		t.Fatalf("live update sent %v", sent)
	}

	// They leave and another player takes slot 2. The kept Player is refused
	// at once, for an update and a read, and nothing is sent.
	report(&Connection{Player: 2, SteamId: 76561197960265729, Generation: 8})
	var refused error
	kept.UpdateRecord("stats", won, "round-2", func(_ *PersistRecord, _ bool, err error) { refused = err })
	if !errors.Is(refused, ErrPlayerLeft) {
		t.Fatalf("a kept Player's update after the slot changed hands: %v", refused)
	}
	refused = nil
	kept.GetRecord("stats", func(_ *PersistRecord, err error) { refused = err })
	if !errors.Is(refused, ErrPlayerLeft) {
		t.Fatalf("a kept Player's read after the slot changed hands: %v", refused)
	}
	if len(sent) != 1 || len(gets) != 0 {
		t.Fatalf("a kept Player's calls were sent: %v %v", sent, gets)
	}

	// The newcomer's own Player reaches the host with their generation.
	PlayerOf(2).UpdateRecord("stats", won, "round-2", nil)
	if len(sent) != 2 || sent[1].GetGeneration() != 8 {
		t.Fatalf("newcomer's update sent %v", sent)
	}

	// Once the slot is empty, no Player of it reaches the host.
	report()
	refused = nil
	PlayerOf(2).UpdateRecord("stats", won, "round-3", func(_ *PersistRecord, _ bool, err error) { refused = err })
	if !errors.Is(refused, ErrPlayerLeft) || len(sent) != 2 {
		t.Fatalf("an empty slot's update: %v %v", refused, sent)
	}
}
