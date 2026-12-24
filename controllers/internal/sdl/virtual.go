package sdl

import (
	"errors"
	"runtime"
	"unsafe"
)

// VirtualJoystick describes a virtual device for AttachVirtual.
type VirtualJoystick struct {
	// Name is the device's name.
	Name string
	// Gamepad is whether the device has the standard gamepad layout.
	Gamepad bool
	// Axes is the axis count.
	Axes uint16
	// Buttons is the button count.
	Buttons uint16
	// Hats is the hat count.
	Hats uint16
}

// AttachVirtual attaches a virtual device, which arrives as an event like a
// real one, and returns its id with an open handle that moves its inputs.
// Callers run on the thread that started SDL's joystick layer, and end the
// device with DetachVirtual.
func (lib *Lib) AttachVirtual(device VirtualJoystick) (id uint32, js uintptr, err error) {
	// Describe the device; SDL copies the name.
	name := append([]byte(device.Name), 0)
	desc := virtualJoystickDesc{
		version:  uint32(unsafe.Sizeof(virtualJoystickDesc{})),
		naxes:    device.Axes,
		nbuttons: device.Buttons,
		nhats:    device.Hats,
		name:     &name[0],
	}
	if device.Gamepad {
		desc.kind = joystickTypeGamepad
	}

	// Attach it and open the handle, or leave nothing attached.
	id = lib.AttachVirtualJoystick(&desc)
	runtime.KeepAlive(name)
	if id == 0 {
		return 0, 0, errors.New("controllers: attach " + device.Name + ": " + lib.GetError())
	}
	if js = lib.OpenJoystick(id); js == 0 {
		err = errors.New("controllers: open " + device.Name + ": " + lib.GetError())
		lib.DetachVirtualJoystick(id)
		return 0, 0, err
	}
	return id, js, nil
}

// DetachVirtual closes the handle js and detaches the virtual device id.
func (lib *Lib) DetachVirtual(id uint32, js uintptr) {
	lib.CloseJoystick(js)
	lib.DetachVirtualJoystick(id)
}

// joystickTypeGamepad is SDL_JOYSTICK_TYPE_GAMEPAD.
const joystickTypeGamepad = 1

// virtualJoystickDesc is SDL_VirtualJoystickDesc on a 64-bit platform: its
// version is its size, 136 bytes, and every callback is left unset.
type virtualJoystickDesc struct {
	// version is the struct's size.
	version uint32
	// kind is the SDL_JoystickType.
	kind uint16
	_    uint16
	// vendor is the USB vendor id.
	vendor uint16
	// product is the USB product id.
	product uint16
	// naxes is the axis count.
	naxes uint16
	// nbuttons is the button count.
	nbuttons uint16
	// nballs is the trackball count.
	nballs uint16
	// nhats is the hat count.
	nhats uint16
	// ntouchpads is the touchpad count.
	ntouchpads uint16
	// nsensors is the sensor count.
	nsensors uint16
	_        [2]uint16
	// buttonMask marks the gamepad buttons the device has.
	buttonMask uint32
	// axisMask marks the gamepad axes the device has.
	axisMask uint32
	_        uint32
	// name is the device's NUL-terminated name.
	name *byte
	_    [11]uintptr
}
