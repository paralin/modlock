package play

import (
	"testing"

	"github.com/paralin/modlock/peernet"
)

// TestJoinStepLines gives each step a joiner can reach its own line, so a
// step added to the daemon is not shown as the generic one.
func TestJoinStepLines(t *testing.T) {
	_, generic := joinStepLine(peernet.JoinStep_JOIN_STEP_UNSPECIFIED)
	seen := map[string]bool{generic: true}
	for value := range peernet.JoinStep_name {
		step := peernet.JoinStep(value)
		if step == peernet.JoinStep_JOIN_STEP_UNSPECIFIED {
			continue
		}
		if _, line := joinStepLine(step); seen[line] {
			t.Errorf("%v shows %q, which another step shows too", step, line)
		} else {
			seen[line] = true
		}
	}
}
