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
	finished bool
	// delay is the first wait in seconds, counted from the first frame when the
	// timer came before one.
	delay   float64
	started bool
	// at is the game time the timer next runs, once started.
	at float64
	// run returns the wait before the timer's next run, and false after its
	// last.
	run func() (time.Duration, bool)
	// site counts the timer's runs while profiling, or is nil for the
	// library's own deferred handlers, which count themselves.
	site *site
}

// Finished reports whether the timer ran its last time or was cancelled.
func (t *Timer) Finished() bool {
	return t.finished
}

// Cancel stops the timer. It does nothing once the timer is finished.
func (t *Timer) Cancel() {
	t.finished = true
}

// clock holds the game time of the latest frame and the timers that have not
// finished, in creation order.
var clock struct {
	now    float64
	known  bool
	timers []*Timer
}

// afterAnywhere, everyAnywhere and sequenceAnywhere are the sites of timers
// made while nobody profiles, made once so that making a timer then walks no
// stack and looks nothing up.
var (
	afterAnywhere    = siteAt("After", "")
	everyAnywhere    = siteAt("Every", "")
	sequenceAnywhere = siteAt("Sequence", "")
)

// located reports whether a timer made now records where it was made: while
// profiling, and while the mod loads, before the first frame, so that the
// timers a mod starts with keep their lines at the cost of one stack walk
// each.
func located() bool {
	return profiling || !clock.known
}

// timerSite returns the site of a timer of kind made by the mod's caller,
// or anywhere when the timer records no location. Call it directly from the
// function the mod called.
func timerSite(kind string, anywhere *site) *site {
	if !located() {
		return anywhere
	}
	return siteAt(kind, caller(3))
}

// After runs fn once, delay from now.
func After(delay time.Duration, fn func()) *Timer {
	return schedule(delay, func() (time.Duration, bool) {
		fn()
		return 0, false
	}, timerSite("After", afterAnywhere))
}

// soon runs fn with the next frame, untimed as a timer, for the library's own
// deferred handlers.
func soon(fn func()) {
	schedule(0, func() (time.Duration, bool) {
		fn()
		return 0, false
	}, nil)
}

// Every runs fn each interval, keeping its cadence through a late frame.
func Every(interval time.Duration, fn func()) *Timer {
	return schedule(interval, func() (time.Duration, bool) {
		fn()
		return interval, true
	}, timerSite("Every", everyAnywhere))
}

// Sequence calls fn on the next frame with the number of times it has run,
// starting at 1. fn returns the wait before it runs again and true, or false to
// end the sequence.
func Sequence(fn func(run int) (wait time.Duration, again bool)) *Timer {
	runs := 0
	return schedule(0, func() (time.Duration, bool) {
		runs++
		return fn(runs)
	}, timerSite("Sequence", sequenceAnywhere))
}

// schedule adds a timer whose first run is delay away.
func schedule(delay time.Duration, run func() (time.Duration, bool), at *site) *Timer {
	t := &Timer{delay: delay.Seconds(), started: clock.known, run: run, site: at}
	if clock.known {
		t.at = clock.now + t.delay
	}
	clock.timers = append(clock.timers, t)
	return t
}

// advanceTimers moves the clock to the frame at seconds and runs the timers that
// came due, at most once each and in the order they came due. A callback that
// panics ends only its own timer. A clock that runs backward, as a new map's
// does, keeps each timer's remaining delay.
func advanceTimers(seconds float64) {
	// Carry the timers across a clock that went back.
	if clock.known && seconds < clock.now {
		shift := seconds - clock.now
		for _, t := range clock.timers {
			if t.started {
				t.at += shift
			}
		}
	}
	clock.now, clock.known = seconds, true

	// Start the timers made before the clock was known, then take the due ones.
	// Timers a callback makes wait for the next frame.
	var due []*Timer
	for _, t := range clock.timers {
		if !t.started {
			t.started = true
			t.at = seconds + t.delay
		}
		if !t.finished && t.at <= seconds {
			due = append(due, t)
		}
	}
	slices.SortStableFunc(due, func(a, b *Timer) int { return cmp.Compare(a.at, b.at) })

	// Run them in order, then drop the finished ones.
	for _, t := range due {
		if !t.finished {
			runTimer(t, seconds)
		}
	}
	clock.timers = slices.DeleteFunc(clock.timers, func(t *Timer) bool { return t.finished })
}

// runTimer runs one due timer and schedules its next run.
func runTimer(t *Timer, seconds float64) {
	// A timer that panics stops, and the others still run.
	defer func() {
		if r := recover(); r != nil {
			t.finished = true
			Log(fmt.Sprintf("timer failed: %v", r))
		}
	}()

	// Run it, timed against its site while profiling.
	var wait time.Duration
	var again bool
	if profiling && t.site != nil {
		timed(t.site, func() { wait, again = t.run() })
	} else {
		wait, again = t.run()
	}

	// Schedule its next run, if it has one.
	if !again {
		t.finished = true
		return
	}
	next := t.at + wait.Seconds()
	if next <= seconds {
		next = seconds + wait.Seconds()
	}
	t.at = next
}
