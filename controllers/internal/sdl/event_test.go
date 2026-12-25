package sdl

import "testing"

// TestEventFields reads each field from where SDL's C struct keeps it.
func TestEventFields(t *testing.T) {
	// A button event's type is its first word, its joystick the fifth, and its
	// button the first byte of the sixth.
	event := Event{EventGamepadButtonDown | 0xffffffff<<32, 0, 7 | 0xff15<<32}
	if event.Kind() != EventGamepadButtonDown || event.Which() != 7 || event.Button() != 0x15 {
		t.Fatalf("read event %#x of joystick %d, button %#x", event.Kind(), event.Which(), event.Button())
	}
}
