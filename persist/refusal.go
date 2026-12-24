package persist

import "fmt"

// Refusal is the error of a call a host refuses: the call broke a rule of
// its record type or a bound, and the record is unchanged. Its text tells
// the mod's author which.
type Refusal string

// Error returns the refusal's text.
func (r Refusal) Error() string { return string(r) }

// refuse returns a Refusal of the formatted text.
func refuse(format string, args ...any) error {
	return Refusal(fmt.Sprintf(format, args...))
}
