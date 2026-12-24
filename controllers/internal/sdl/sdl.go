// Package sdl loads SDL3 at run time and calls the parts of it that read game
// controllers. It hides where each platform keeps the library, how a Windows PC
// without one gets it, and how SDL lays out the structs it passes, so its
// caller sees one Lib whose functions keep SDL's names.
package sdl

import (
	"cmp"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"reflect"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// ErrUnavailable is returned by Load when no SDL3 library can be loaded.
var ErrUnavailable = errors.New("controllers: SDL3 is not installed")

// SDL subsystem flags, from SDL_init.h.
const (
	initJoystick = 0x200
	initGamepad  = 0x2000
	// InitReader is every subsystem the reader starts.
	InitReader = initJoystick | initGamepad
)

// AxisMax is the largest axis magnitude.
const AxisMax = 32767

// GamepadAxisCount is the number of SDL_GamepadAxis values: the two sticks'
// x and y, then the left and right triggers.
const GamepadAxisCount = 6

// Gamepad buttons, from SDL_GamepadButton in SDL_gamepad.h.
const (
	// GamepadButtonLastFace is the last of the buttons from 0 that every
	// gamepad layout names.
	GamepadButtonLastFace = 15
	// GamepadButtonTouchpad is the touchpad's button.
	GamepadButtonTouchpad = 20
	// GamepadButtonCount is the number of buttons.
	GamepadButtonCount = 26
)

// guidSymbol is the struct-returning function each platform calls its own way.
const guidSymbol = "SDL_GetJoystickGUID"

// joystickGUID is SDL_GUID, sixteen bytes returned by value. Two words keep it
// in the two return registers purego reads on amd64 and arm64.
type joystickGUID struct {
	// lo is the GUID's first eight bytes, little-endian.
	lo uint64
	// hi is the GUID's last eight bytes, little-endian.
	hi uint64
}

// String formats the GUID as SDL_GUIDToString does, its bytes in hexadecimal.
func (g joystickGUID) String() string {
	var b [16]byte
	binary.LittleEndian.PutUint64(b[:8], g.lo)
	binary.LittleEndian.PutUint64(b[8:], g.hi)
	return hex.EncodeToString(b[:])
}

// Lib holds the SDL3 functions the reader calls, resolved from a loaded
// library. Each exported function field binds the symbol "SDL_" and its name,
// or the one its sdl tag names. Every pointer is an SDL handle owned by SDL.
type Lib struct {
	// running holds one reader's Run at a time in the process. SDL keeps one
	// event queue per process, so a second reader pumping it would take the
	// first one's hotplug and input events.
	running sync.Mutex
	// guid returns SDL_GetJoystickGUID(js), whose struct return each
	// platform's file calls in its own way.
	guid func(js uintptr) joystickGUID

	// SetHint sets the SDL hint name to value before init.
	SetHint func(name, value string) bool
	// InitSubSystem initializes the SDL subsystems in flags.
	InitSubSystem func(flags uint32) bool
	// QuitSubSystem shuts down the SDL subsystems in flags.
	QuitSubSystem func(flags uint32)
	// GetError returns the calling thread's last SDL error message.
	GetError func() string
	// Free releases memory SDL allocated for the caller.
	Free func(mem unsafe.Pointer) `sdl:"SDL_free"`
	// WaitEventTimeout waits up to ms milliseconds for the next event.
	WaitEventTimeout func(event *Event, ms int32) bool
	// PollEvent takes the next queued event without waiting.
	PollEvent func(event *Event) bool
	// PushEvent queues event, waking a waiting reader.
	PushEvent func(event *Event) bool

	// GetJoysticks returns the connected joystick IDs and stores their count.
	GetJoysticks func(count *int32) unsafe.Pointer
	// IsGamepad reports whether joystick id has a gamepad mapping.
	IsGamepad func(id uint32) bool
	// OpenJoystick opens joystick id as a raw joystick.
	OpenJoystick func(id uint32) uintptr
	// CloseJoystick closes an opened joystick.
	CloseJoystick func(js uintptr)
	// OpenGamepad opens joystick id as a mapped gamepad.
	OpenGamepad func(id uint32) uintptr
	// CloseGamepad closes an opened gamepad.
	CloseGamepad func(pad uintptr)
	// GetGamepadJoystick returns the joystick underlying pad.
	GetGamepadJoystick func(pad uintptr) uintptr
	// GetJoystickName returns the device name of js.
	GetJoystickName func(js uintptr) string
	// GetJoystickVendor returns the USB vendor ID of js.
	GetJoystickVendor func(js uintptr) uint16
	// GetJoystickProduct returns the USB product ID of js.
	GetJoystickProduct func(js uintptr) uint16
	// GetNumJoystickAxes returns how many axes js has.
	GetNumJoystickAxes func(js uintptr) int32
	// GetNumJoystickButtons returns how many buttons js has.
	GetNumJoystickButtons func(js uintptr) int32
	// GetNumJoystickHats returns how many hats js has.
	GetNumJoystickHats func(js uintptr) int32
	// GetJoystickAxis returns the current value of a raw axis.
	GetJoystickAxis func(js uintptr, axis int32) int16
	// GetJoystickButton reports whether a raw button is pressed.
	GetJoystickButton func(js uintptr, button int32) bool
	// GetJoystickHat returns the current position of a hat.
	GetJoystickHat func(js uintptr, hat int32) uint8
	// GetGamepadAxis returns the current value of a mapped gamepad axis.
	GetGamepadAxis func(pad uintptr, axis int32) int16
	// GetGamepadButton reports whether a mapped gamepad button is pressed.
	GetGamepadButton func(pad uintptr, button int32) bool

	// AttachVirtualJoystick creates a virtual joystick from desc and returns its ID.
	AttachVirtualJoystick func(desc *virtualJoystickDesc) uint32
	// DetachVirtualJoystick removes virtual joystick id.
	DetachVirtualJoystick func(id uint32) bool
	// SetJoystickVirtualAxis sets a virtual joystick axis value.
	SetJoystickVirtualAxis func(js uintptr, axis int32, value int16) bool
	// SetJoystickVirtualButton sets a virtual joystick button state.
	SetJoystickVirtualButton func(js uintptr, button int32, down bool) bool
	// SetJoystickVirtualHat sets a virtual joystick hat position.
	SetJoystickVirtualHat func(js uintptr, hat int32, value uint8) bool
	// UpdateJoysticks pumps joystick state so virtual changes become visible.
	UpdateJoysticks func()
}

// newLib resolves the reader's functions through resolve, wrapping
// SDL_GetJoystickGUID's address with guid, the platform's struct-return call.
func newLib(resolve func(string) (uintptr, error), guid func(addr uintptr) func(js uintptr) joystickGUID) (*Lib, error) {
	// Bind every exported function field to its symbol.
	lib := &Lib{}
	if err := lib.register(resolve); err != nil {
		return nil, err
	}

	// Bind the struct-returning GUID call the platform's way.
	addr, err := resolveSymbol(resolve, guidSymbol)
	if err != nil {
		return nil, err
	}
	lib.guid = guid(addr)
	return lib, nil
}

// register resolves every exported function field in lib, returning the
// first missing symbol.
func (lib *Lib) register(resolve func(string) (uintptr, error)) error {
	fields := reflect.ValueOf(lib).Elem()
	for _, field := range reflect.VisibleFields(fields.Type()) {
		if !field.IsExported() {
			continue
		}
		addr, err := resolveSymbol(resolve, cmp.Or(field.Tag.Get("sdl"), "SDL_"+field.Name))
		if err != nil {
			return err
		}
		purego.RegisterFunc(fields.FieldByIndex(field.Index).Addr().Interface(), addr)
	}
	return nil
}

// resolveSymbol resolves name, naming it in the error when it is missing.
func resolveSymbol(resolve func(string) (uintptr, error), name string) (uintptr, error) {
	addr, err := resolve(name)
	if err != nil {
		return 0, errors.New("controllers: resolve " + name + ": " + err.Error())
	}
	return addr, nil
}

// openFirst opens the first of names that loads, adding each failure to
// failures.
func openFirst(failures []error, names ...string) (*Lib, []error) {
	for _, name := range names {
		lib, err := openLib(name)
		if err == nil {
			return lib, failures
		}
		failures = append(failures, err)
	}
	return nil, failures
}

// configure sets the process-wide hints the reader relies on. SDL reads some
// of them only when a subsystem starts, so the cache calls it once, when it
// keeps the library and before anything starts SDL.
//
// The reader reads devices in the background and leaves their reports and
// lights as other programs set them. It reads them only through the system's
// own drivers: SDL's libusb backend opens raw USB devices, which a desktop
// can hold behind a permission prompt that blocks SDL_InitSubSystem until
// someone answers it.
func (lib *Lib) configure() {
	// Read only through system drivers, in the background, leaving reports and lights alone.
	lib.SetHint("SDL_HIDAPI_LIBUSB", "0")
	lib.SetHint("SDL_JOYSTICK_ALLOW_BACKGROUND_EVENTS", "1")
	lib.SetHint("SDL_JOYSTICK_ENHANCED_REPORTS", "0")
	lib.SetHint("SDL_JOYSTICK_HIDAPI_PS5_PLAYER_LED", "0")
	lib.SetHint("SDL_JOYSTICK_THREAD", "1")
}

// JoystickGUID returns the GUID of js as SDL_GUIDToString writes it.
func (lib *Lib) JoystickGUID(js uintptr) string {
	return lib.guid(js).String()
}

// Joysticks returns the ids of the attached joysticks.
func (lib *Lib) Joysticks() []uint32 {
	// Ask SDL for the list, which the caller frees.
	var count int32
	ids := lib.GetJoysticks(&count)
	if ids == nil {
		return nil
	}
	defer lib.Free(ids)

	// Copy it out of SDL's memory.
	return append([]uint32(nil), unsafe.Slice((*uint32)(ids), count)...)
}

// Session runs fn on one locked OS thread with the reader's SDL subsystems
// initialized, serialized against any other session in the process, and wakes
// SDL's event loop when ctx ends.
func (lib *Lib) Session(ctx context.Context, fn func() error) error {
	// SDL reads devices on the thread that started it.
	lib.running.Lock()
	defer lib.running.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Start SDL's joystick and gamepad layers, and wake them when ctx ends.
	if !lib.InitSubSystem(InitReader) {
		return errors.New("controllers: start SDL: " + lib.GetError())
	}
	defer lib.QuitSubSystem(InitReader)
	defer context.AfterFunc(ctx, lib.Wake)()
	return fn()
}

// Wake pushes a user event, which ends a wait on the thread reading events.
// It does nothing while the event queue is not running.
func (lib *Lib) Wake() {
	ev := Event{eventUser}
	lib.PushEvent(&ev)
}

// Drain applies every queued event with apply.
func (lib *Lib) Drain(ev *Event, apply func(*Event)) {
	for lib.PollEvent(ev) {
		apply(ev)
	}
}
