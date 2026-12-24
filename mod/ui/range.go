package ui

import "github.com/paralin/modlock/mod"

// hold passes a move's values to OnMove, each other phase of a hold to
// OnHold, and a release's values to OnChange.
func (e Range) hold(p mod.Player, event *mod.RangeEvent) {
	if event.GetPhase() == mod.ActionPhaseMoved {
		call(e.OnMove, p, event.GetValues())
		return
	}
	if e.OnHold != nil {
		e.OnHold(p, event.GetHandle(), event.GetPhase())
	}
	if event.GetPhase() == mod.ActionPhaseReleased {
		call(e.OnChange, p, event.GetValues())
	}
}
