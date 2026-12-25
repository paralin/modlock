package console

import (
	"testing"

	"github.com/paralin/modlock/source2/vconsole"
)

// TestStopEndsAWait stops a wait for a game that never opens its console, which
// then reports nothing, however often it is stopped.
func TestStopEndsAWait(t *testing.T) {
	c := Connect(vconsole.LocalAddress(1), func(*vconsole.Session, error) { t.Error("a stopped wait reported a console") })
	c.Stop()
	c.Stop()
	if c.session != nil {
		t.Error("a stopped wait connected")
	}
}

// TestStopWithoutAConsole stops the console of a session that has none.
func TestStopWithoutAConsole(t *testing.T) {
	var c *Console
	c.Stop()
}
