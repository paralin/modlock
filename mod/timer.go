package mod

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

// Timer is one scheduled callback. Time is the game's, so a paused game holds
// its timers. A tick is 1/64 second.
type Timer struct {
	// finished is set once the timer ran its last time or was cancelled.
	finished bool
	// delay is the first wait in seconds, counted from the first frame when the
	// timer came before one.
	delay float64
	// started is false until the clock is known.
	started bool
	// at is the game time the timer next runs, once started.
	at float64
	// run returns the wait before the timer's next run, and false after its
	// last.
	run func() (time.Duration, bool)
}

// Finished reports whether the timer ran its last time or was cancelled.
func (t *Timer) Finished() bool {
	return t.finished
}

// Cancel stops the timer. It does nothing once the timer is finished.
func (t *Timer) Cancel() {
	t.finished = true
}

// fire runs the due timer in the frame at seconds and schedules its next run.
func (t *Timer) fire(seconds float64) {
	// A callback that panics finishes its timer.
	defer func() {
		if r := recover(); r != nil {
			t.finished = true
			Log(fmt.Sprintf("timer failed: %v", r))
		}
	}()

	// Finish the timer after its last run.
	wait, again := t.run()
	if !again {
		t.finished = true
		return
	}

	// Keep the timer's own cadence, unless that time is already past.
	next := t.at + wait.Seconds()
	if next <= seconds {
		next = seconds + wait.Seconds()
	}
	t.at = next
}

// After runs fn once, delay from now.
func After(delay time.Duration, fn func()) *Timer {
	return clock.schedule(delay, func() (time.Duration, bool) {
		fn()
		return 0, false
	})
}

// Every runs fn each interval, keeping its cadence through a late frame.
func Every(interval time.Duration, fn func()) *Timer {
	return clock.schedule(interval, func() (time.Duration, bool) {
		fn()
		return interval, true
	})
}

// Sequence calls fn on the next frame with the number of times it has run,
// starting at 1. fn returns the wait before it runs again and true, or false to
// end the sequence.
func Sequence(fn func(run int) (wait time.Duration, again bool)) *Timer {
	runs := 0
	return clock.schedule(0, func() (time.Duration, bool) {
		runs++
		return fn(runs)
	})
}

// gameClock runs timers by the game time of each frame.
type gameClock struct {
	// now is the game time of the latest frame, in seconds.
	now float64
	// known is false until the first frame.
	known bool
	// timers are the timers that have not finished, in creation order.
	timers []*Timer
}

// clock runs the default module's timers.
var clock gameClock

// schedule adds a timer whose first run is delay away.
func (c *gameClock) schedule(delay time.Duration, run func() (time.Duration, bool)) *Timer {
	t := &Timer{delay: delay.Seconds(), started: c.known, run: run}
	if c.known {
		t.at = c.now + t.delay
	}
	c.timers = append(c.timers, t)
	return t
}

// advance moves the clock to the frame at seconds and runs the timers that
// came due, at most once each and in the order they came due. A callback that
// panics ends only its own timer. A clock that runs backward, as a new map's
// does, keeps each timer's remaining delay.
func (c *gameClock) advance(seconds float64) {
	// Carry the timers across a clock that went back.
	if c.known && seconds < c.now {
		shift := seconds - c.now
		for _, t := range c.timers {
			if t.started {
				t.at += shift
			}
		}
	}
	c.now, c.known = seconds, true

	// Start the timers made before the clock was known, then take the due ones.
	// Timers a callback makes wait for the next frame.
	var due []*Timer
	for _, t := range c.timers {
		if !t.started {
			t.started = true
			t.at = seconds + t.delay
		}
		if !t.finished && t.at <= seconds {
			due = append(due, t)
		}
	}
	slices.SortStableFunc(due, func(a, b *Timer) int { return cmp.Compare(a.at, b.at) })

	// Run them, then drop the timers that finished.
	for _, t := range due {
		if !t.finished {
			t.fire(seconds)
		}
	}
	c.timers = slices.DeleteFunc(c.timers, func(t *Timer) bool { return t.finished })
}
