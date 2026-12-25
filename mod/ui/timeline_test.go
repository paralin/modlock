package ui

import (
	"testing"

	"github.com/paralin/modlock/mod"
	uipb "github.com/paralin/modlock/src/wasm/ui"
)

// TestTimelines numbers each run anew, replaces a timeline played again, and
// drops a cancelled one.
func TestTimelines(t *testing.T) {
	// Play one twice beside another.
	_, client := useLibrary(t)
	p := mod.PlayerOf(0)
	spin := Timeline{Steps: []TimelineStep{{At: 1, Measure: "wheel", Class: "lit big", Sound: "tick", Seconds: 0.5}}}
	PlayTimeline(p, "spin", spin)
	PlayTimeline(p, "intro", Timeline{Game: true})
	PlayTimeline(p, "spin", spin)
	timelines := client.nodes[""].GetTimelines()
	if len(timelines) != 2 || timelines[0].GetId() != "spin" || timelines[0].GetRun() != 3 || timelines[1].GetRun() != 2 {
		t.Fatalf("the screen plays %v", timelines)
	}
	if timelines[1].GetClock() != uipb.TimelineClock_TIMELINE_CLOCK_GAME || timelines[0].GetClock() == timelines[1].GetClock() {
		t.Fatalf("the timelines run by %v and %v", timelines[0].GetClock(), timelines[1].GetClock())
	}
	if step := timelines[0].GetSteps()[0]; step.GetMeasure() != "wheel" || len(step.GetClasses()) != 2 || step.GetSound() != "tick" {
		t.Fatalf("the step went as %v", step)
	}

	// Cancel it twice, which sends one change.
	if !CancelTimeline(p, "spin") || len(client.nodes[""].GetTimelines()) != 1 {
		t.Fatalf("the screen still plays %v", client.nodes[""].GetTimelines())
	}
	sent := len(client.changes)
	if !CancelTimeline(p, "spin") || len(client.changes) != sent {
		t.Fatal("a timeline cancelled before was sent again")
	}
}
