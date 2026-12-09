package ui

// Clock counts a label's time in the player's game, so the mod draws it once
// and not every second. It starts at Seconds as the player first sees it and
// counts down to zero, or up when Up is set, unless Paused. A change to any of
// its fields starts the count again from Seconds; change Run to restart the
// same clock, such as at each round.
type Clock struct {
	// Seconds is the time the clock starts from.
	Seconds float64
	// Up counts up from Seconds in place of down to zero.
	Up bool
	// Paused holds the clock at its time.
	Paused bool
	// Format writes the clock's time; unset is ClockMinutes.
	Format ClockFormat
	// Run restarts the same clock each time it changes.
	Run uint32
}
