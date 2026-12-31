package ui

// TopBarBadge draws a small badge over a corner of a player's top-bar portrait.
type TopBarBadge struct {
	// Image is a content image path (supporting "{addon}"); empty draws a pill or dot.
	Image string
	// Color tints the image or fills the badge background as "#rrggbb" or "#rrggbbaa".
	Color string
	// Text is an optional short label on the badge (at most 16 bytes).
	Text string
	// Size is the badge's size in pixels (8 to 40; 0 defaults to 20).
	Size float32
}
