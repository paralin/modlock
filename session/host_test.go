package session

import (
	"slices"
	"testing"

	"github.com/paralin/modlock/src/wasm"
)

// TestHostArgumentsNameTheGameMode names a game mode to the host only for a
// session that asks for one other than the standard match.
func TestHostArgumentsNameTheGameMode(t *testing.T) {
	standard := hostArguments(HostConfig{}, nativePath)
	if slices.Contains(standard, "--game-mode") {
		t.Errorf("standard match arguments = %q", standard)
	}
	brawl := hostArguments(HostConfig{GameMode: wasm.Manifest_GAME_MODE_STREET_BRAWL}, nativePath)
	at := slices.Index(brawl, "--game-mode")
	if at < 0 || brawl[at+1] != "GAME_MODE_STREET_BRAWL" {
		t.Errorf("Street Brawl arguments = %q", brawl)
	}
}
