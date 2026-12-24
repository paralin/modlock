package studio

// Picture is one shot, the file its picture is saved to and what it shows.
type Picture struct {
	// Shot is what the page draws.
	Shot *Shot
	// File is where its picture goes.
	File string
	// Subject names what it shows.
	Subject string
}

// Open opens the game's assets, with the archives over read over them. It
// fails when the game is missing.
type Open func(over ...string) (*Assets, error)
