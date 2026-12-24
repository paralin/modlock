package sdl

// SDL event types, from SDL_events.h.
const (
	EventJoystickButtonDown = 0x603
	EventJoystickButtonUp   = 0x604
	EventJoystickAdded      = 0x605
	EventJoystickRemoved    = 0x606
	EventGamepadButtonDown  = 0x651
	EventGamepadButtonUp    = 0x652
	eventUser               = 0x8000
	// EventInputFirst and EventInputEnd bound the joystick and gamepad event
	// types, every one of which may change an input.
	EventInputFirst = 0x600
	EventInputEnd   = 0x700
)

// Event is SDL_Event, a 128-byte union whose first field is its type. A
// device or button event keeps the joystick id at byte 16, and a button
// event the button at byte 20.
type Event [16]uint64

// Kind returns the event's type.
func (e *Event) Kind() uint32 {
	return uint32(e[0])
}

// Which returns the joystick id of a device or button event.
func (e *Event) Which() uint32 {
	return uint32(e[2])
}

// Button returns the button of a button event.
func (e *Event) Button() uint8 {
	return uint8(e[2] >> 32)
}
