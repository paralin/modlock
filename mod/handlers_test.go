package mod

import "testing"

func TestPanickingFrameHandlerLeavesTheNext(t *testing.T) {
	// The first handler panics and the second records that it ran.
	ran := 0
	h := &handlers{frames: []func(*FrameEvent){
		func(*FrameEvent) { panic("boom") },
		func(*FrameEvent) { ran++ },
	}}

	// The frame succeeds and the second handler runs.
	if err := h.Frame(&FrameEvent{TimeSeconds: 1}); err != nil || ran != 1 {
		t.Fatalf("err = %v, ran = %d", err, ran)
	}
}

func TestPanickingDamageHandlerEditsAreDiscarded(t *testing.T) {
	// The first handler edits its copy of the hit and panics; the second halves it.
	var seen []float32
	h := &handlers{damages: []func(*DamageEvent) *DamageResult{
		func(hit *DamageEvent) *DamageResult {
			hit.Amount = 999
			panic("half done")
		},
		func(hit *DamageEvent) *DamageResult {
			seen = append(seen, hit.Amount)
			half := hit.Amount / 2
			return &DamageResult{Amount: &half}
		},
	}}

	// The second handler sees the hit as the host sent it and its answer applies.
	result, err := h.Damage(&DamageEvent{Amount: 40})
	if err != nil || len(seen) != 1 || seen[0] != 40 || result.GetAmount() != 20 {
		t.Fatalf("err = %v, seen = %v, result = %v", err, seen, result)
	}
}

func TestDamageHandlersHearEachSidesPlayer(t *testing.T) {
	// A hero in slot 3 hits a hero in slot 1; each handler hears both slots.
	var heard [][2]int32
	h := &handlers{
		damages: []func(*DamageEvent) *DamageResult{func(hit *DamageEvent) *DamageResult {
			heard = append(heard, [2]int32{hit.GetVictimPlayer(), hit.GetAttackerPlayer()})
			return nil
		}},
		damageds: []func(*DamagedEvent){func(hit *DamagedEvent) {
			heard = append(heard, [2]int32{hit.GetVictimPlayer(), hit.GetAttackerPlayer()})
		}},
	}
	_, _ = h.Damage(&DamageEvent{VictimPlayer: 1, AttackerPlayer: 3})
	_ = h.Damaged(&DamagedEvent{VictimPlayer: 1, AttackerPlayer: -1})
	if len(heard) != 2 || heard[0] != [2]int32{1, 3} || heard[1] != [2]int32{1, -1} {
		t.Fatalf("heard = %v", heard)
	}
}
