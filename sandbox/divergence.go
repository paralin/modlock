package sandbox

import "fmt"

// Divergence is an event on which a Twin's builds differ, and how.
type Divergence struct {
	// Event counts the events delivered, from 1.
	Event int
	// Method is the event's method.
	Method string
	// Reference is what the reference did where the builds part.
	Reference string
	// Candidate is what the candidate did there.
	Candidate string
	// Unheard names the events that the reference asked for as it started and
	// the candidate did not, such as "damage" and "chat". The candidate never
	// calls the mod's handlers for them.
	Unheard []string
	// Uncalled names the host calls that the candidate made fewer times than
	// the reference did in the event.
	Uncalled []string
	// Failed reports that the candidate failed where the reference did not.
	Failed bool
}

// Loses reports whether the candidate does less than the reference, rather
// than the same with other values.
func (d *Divergence) Loses() bool {
	return len(d.Unheard) != 0 || len(d.Uncalled) != 0 || d.Failed
}

// Error describes the divergence.
func (d *Divergence) Error() string {
	return fmt.Sprintf("event %d (%s): the reference %s, the candidate %s", d.Event, d.Method, d.Reference, d.Candidate)
}
