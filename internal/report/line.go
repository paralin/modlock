package report

// Mark says what a line tells a person. The printer draws each as a symbol.
type Mark int

const (
	// None is plain text.
	None Mark = iota
	// Wait is work in progress.
	Wait
	// Retry is work that failed and starts again.
	Retry
	// Detail is a fact about the work.
	Detail
	// Good is work that succeeded.
	Good
	// Ready is something the person can use now.
	Ready
	// Stand is a stand-in for what the person asked for.
	Stand
	// Arrive is a player who joined.
	Arrive
	// Leave is a player who left.
	Leave
	// Reload is a mod that was replaced as it ran.
	Reload
	// Hint is what the person can do next.
	Hint
	// Warn is a problem that leaves the rest working.
	Warn
	// Fail is work that failed.
	Fail
)

// Line is one line for a person.
type Line struct {
	// Mark is what the line tells.
	Mark Mark
	// Label names the fact in Text, or is empty.
	Label string
	// Text is the line without its mark and label.
	Text string
}
