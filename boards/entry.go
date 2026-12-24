package boards

// Entry is one entrant's score in a submission.
type Entry struct {
	// SteamID is the scoring player.
	SteamID uint64
	// Members are the team's players, the scoring one included, on a board
	// that ranks teams, and none on a board of single players.
	Members []uint64
	// Value is the entry's score in the board's unit.
	Value int64
	// Tiebreak ranks equal values, lower first.
	Tiebreak int64
}
