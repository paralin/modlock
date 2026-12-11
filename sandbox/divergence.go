package sandbox

import "fmt"

// Divergence is the first event on which a Twin's builds differ, and how.
type Divergence struct {
	// Event counts the events delivered, from 1.
	Event int
	// Method is the event's method.
	Method string
	// Reference is what the reference did where the builds part.
	Reference string
	// Candidate is what the candidate did there.
	Candidate string
}

// Error describes the divergence.
func (d *Divergence) Error() string {
	return fmt.Sprintf("event %d (%s): the reference %s, the candidate %s", d.Event, d.Method, d.Reference, d.Candidate)
}
