package ui

// Transition animates each change of an element's style, and the move to its
// hover style and back, over Seconds after Delay. Easing is EaseOut unless
// set.
type Transition struct {
	// Seconds is how long each change takes.
	Seconds float32
	// Delay is how long each change waits before it starts, in seconds.
	Delay float32
	// Easing is EaseOut, EaseIn, EaseInOut or Linear.
	Easing Easing
	// Curve shapes the change in place of Easing as a cubic Bezier curve's
	// two control points, [x1, y1, x2, y2], as CSS's cubic-bezier: each x is a
	// share of the time from 0 to 1, and a y outside 0 to 1 overshoots.
	Curve []float32
}
