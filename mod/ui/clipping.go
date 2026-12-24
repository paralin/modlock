package ui

// Clipping draws only part of an element and its children. Rect is a box,
// [top, right, bottom, left], each side a percent of the element's size from
// its top or left edge. Without Rect, the clip is a slice of a circle about
// Center, [x, y] percents of the element's size and its middle unless set,
// through Sweep degrees from Start, as the game draws a cooldown ring. A
// transition does not ease a clip; draw it again to fill a ring over time.
type Clipping struct {
	// Rect is the box, [top, right, bottom, left], in percents.
	Rect []float32
	// Center is the slice's center, [x, y] in percents.
	Center []float32
	// Start is the angle the slice starts at, in degrees.
	Start float32
	// Sweep is how far the slice runs from Start, in degrees.
	Sweep float32
}
