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
