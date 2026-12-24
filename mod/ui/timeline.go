package ui

import (
	"slices"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// Timeline is a timed presentation. Its steps run on the player's own time,
// or, with Game set, hold while the game is paused.
type Timeline struct {
	// Game makes the timeline follow the game clock.
	Game bool
	// Steps lists the timed presentation changes.
	Steps []TimelineStep
}

// TimelineStep is one moment of a timeline, At seconds from its start, 0 to
// 60. From then on the elements whose Measure the step names take its look:
// Class adds classes from the mod's sheets, separated by spaces, and Style is
// laid over each element's own, setting, as a hover does, only what the
// element's style sets or what has a resting value. A step's look replaces
// the look an earlier step gave the same measure. Sound plays the game's
// sound event, cut after Seconds unless Seconds is zero.
type TimelineStep struct {
	// At is the offset in seconds from the start.
	At float32
	// Measure selects the elements this step changes.
	Measure string
	// Class adds classes from the mod style sheets.
	Class string
	// Style overlays the selected elements.
	Style *Style
	// Sound plays the named game sound event.
	Sound string
	// Seconds bounds the sound duration when nonzero.
	Seconds float32
}

// PlayTimeline starts timeline id in player's interface, or starts it again
// from its start, taking back the looks its last run gave. A finished
// timeline keeps its last looks until it is played again or cancelled. A
// renderer that reloads mid-run shows the run's last looks and plays none of
// its sounds.
func PlayTimeline(p mod.Player, id string, t Timeline) bool {
	return lib.playTimeline(p, id, t)
}

// playTimeline starts a new run of timeline id in the player's view.
func (l *library) playTimeline(p mod.Player, id string, t Timeline) bool {
	// Encode the run, numbered after every earlier one.
	wire := &uipb.Timeline{Id: id, Run: l.nextRun}
	l.nextRun++
	if t.Game {
		wire.Clock = uipb.TimelineClock_TIMELINE_CLOCK_GAME
	}
	for _, step := range t.Steps {
		wire.Steps = append(wire.Steps, &uipb.TimelineStep{
			At:      step.At,
			Measure: step.Measure,
			Classes: classes(step.Class),
			Style:   wireStyle(step.Style),
			Sound:   step.Sound,
			Seconds: step.Seconds,
		})
	}

	// Replace the timeline of that id, or add it.
	v := l.viewOf(p)
	if at := v.timeline(id); at < 0 {
		v.timelines = append(v.timelines, wire)
	} else {
		v.timelines[at] = wire
	}
	return l.draw(v)
}

// CancelTimeline stops timeline id in player's interface, taking back its
// looks and playing none of its sounds still to come.
func CancelTimeline(p mod.Player, id string) bool {
	return lib.cancelTimeline(p, id)
}

// cancelTimeline drops timeline id from the player's view. One the view does
// not hold is cancelled already, and sends nothing.
func (l *library) cancelTimeline(p mod.Player, id string) bool {
	// Find the timeline the view holds.
	v := l.viewOf(p)
	at := v.timeline(id)
	if at < 0 {
		return true
	}

	// Drop it and redraw.
	v.timelines = slices.Delete(v.timelines, at, at+1)
	return l.draw(v)
}

// timeline returns the place of timeline id among the view's, or -1.
func (v *view) timeline(id string) int {
	return slices.IndexFunc(v.timelines, func(each *uipb.Timeline) bool { return each.Id == id })
}
