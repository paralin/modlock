package ui

import (
	"slices"
	"strconv"

	"github.com/paralin/modlock/mod"
)

// Toast shows player text in a notice at the lower left for four seconds.
// Notices stack, newest last, slide in, and fade as they expire.
func Toast(p mod.Player, text string) bool {
	return ToastFor(p, text, toastSeconds)
}

// toastSeconds is how long Toast shows a notice.
const toastSeconds = 4

// ToastFor shows player text in a notice for seconds, as Toast does.
func ToastFor(p mod.Player, text string, seconds float64) bool {
	return lib.toastFor(p, text, seconds)
}

// maxNotices bounds the stack; a newer notice pushes out the oldest.
const maxNotices = 4

// toastFor adds a notice that expires seconds from now on the game clock.
func (l *library) toastFor(p mod.Player, text string, seconds float64) bool {
	// Add the notice, keeping only the newest few.
	v := l.viewOf(p)
	v.notices = append(v.notices, notice{id: l.nextNotice, text: text, until: l.now + seconds})
	l.nextNotice++
	if len(v.notices) > maxNotices {
		v.notices = slices.Delete(v.notices, 0, len(v.notices)-maxNotices)
	}
	return l.draw(v)
}

// notice is one toast, shown until the game clock passes until.
type notice struct {
	// id numbers the notice, which keys it in the stack.
	id int
	// text is what the notice says.
	text string
	// until is when the notice expires, on the game clock.
	until float64
}

// tick advances the clock to the frame at seconds and fades expiring notices.
func (l *library) tick(seconds float64) {
	l.now = seconds
	for _, v := range l.views {
		// Redraw only a view that lost a notice.
		before := len(v.notices)
		if before == 0 {
			continue
		}
		v.notices = slices.DeleteFunc(v.notices, func(n notice) bool { return n.until <= l.now })
		if len(v.notices) != before {
			l.draw(v)
		}
	}
}

// notices stacks the notices at the lower left, newest at the bottom, clear of
// the game's health, weapon and spirit stats and the status icons above them.
func notices(stack []notice) Node {
	// Each notice slides in from the left and fades as it expires; the stack
	// fades with its last notice.
	motion := &Transition{Seconds: 0.25, Easing: EaseOut}
	enter := &Style{Opacity: new(float32(0)), Translate: []float32{-16, 0}}
	exit := &Style{Opacity: new(float32(0))}
	labels := make(Nodes, len(stack))
	for i, each := range stack {
		labels[i] = Label{
			Key: strconv.Itoa(each.id),
			Style: Style{
				HorizontalAlign: Left,
				Margin:          Edges{4, 0, 0, 0},
				Padding:         Edges{5, 10},
				Background:      "#101418d8",
				Color:           "#f2f2f2",
				FontSize:        16,
				BorderRadius:    4,
				Transition:      motion,
			},
			Enter: enter,
			Exit:  exit,
			Text:  each.text,
		}
	}
	return Panel{
		Style: Style{
			Width:           FitChildren,
			Height:          FitChildren,
			Flow:            Down,
			HorizontalAlign: Left,
			VerticalAlign:   Bottom,
			Margin:          Edges{0, 0, 260, 24},
			Transition:      motion,
		},
		Exit:     exit,
		Children: labels,
	}
}
