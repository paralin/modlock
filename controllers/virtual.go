package controllers

import (
	"math"
	"os"
	"time"

	"github.com/paralin/modlock/controllers/internal/sdl"
)

// VirtualEnv names the environment variable that, set to 1, makes every
// Reader in the process stream two virtual devices beside the real ones.
//
// The devices let a controller mod be built and measured on a PC with none:
//
//   - "Modlock virtual gamepad", a gamepad whose left stick's x traces the
//     wall clock, (t mod 2 s) / 1 s - 1, so a mod decodes when the value was
//     read as (x + 1) seconds past an even second and compares it with its own
//     clock. Its left stick's y and its right stick circle once every 4 s, its
//     triggers ramp up over each second, and its south button is tapped for
//     one sample at each quarter second, a press and a release shorter than a
//     server frame.
//   - "Modlock virtual radio", a joystick with eight axes, four buttons and a
//     hat, as a radio transmitter in USB joystick mode looks. Axis k is
//     sin(2π t / 4 s + kπ / 4), button k is held during second k of each 4 s,
//     and the hat points up, right, down and left in turn, a second each.
const VirtualEnv = "MODLOCK_VIRTUAL_CONTROLLERS"

// virtualPeriod is the clock axis's period.
const virtualPeriod = 2 * time.Second

// virtualTurn is the period of the circling sticks and waving radio axes.
const virtualTurn = 4 * time.Second

// virtualTapMillis is the gap between the pad's south button taps.
const virtualTapMillis = 250

// millisPerSecond converts the clock's milliseconds to seconds.
const millisPerSecond = 1000

// The virtual devices' input counts.
const (
	padAxes      = 6
	padButtons   = 15
	radioAxes    = 8
	radioButtons = 4
	radioHats    = 1
)

// virtualDevices are the devices VirtualEnv asks for, open so the reader can
// move their inputs.
type virtualDevices struct {
	// lib is the running SDL3.
	lib *sdl.Lib
	// pad is the virtual gamepad.
	pad virtualDevice
	// radio is the virtual radio.
	radio virtualDevice
	// tap is the quarter second whose tap began.
	tap int64
	// tapped is whether the button is still down from tap.
	tapped bool
}

// virtualDevice is one attached device.
type virtualDevice struct {
	// id is the device's joystick id.
	id uint32
	// js is the handle that moves its inputs.
	js uintptr
}

// wantVirtual reports whether VirtualEnv asks for virtual devices.
func wantVirtual() bool {
	return os.Getenv(VirtualEnv) == "1"
}

// openVirtual attaches the virtual gamepad and radio. Callers run on the
// thread that started SDL's joystick layer.
func openVirtual(lib *sdl.Lib) (*virtualDevices, error) {
	// Attach the gamepad.
	v := &virtualDevices{lib: lib}
	var err error
	v.pad.id, v.pad.js, err = lib.AttachVirtual(sdl.VirtualJoystick{
		Name: "Modlock virtual gamepad", Gamepad: true, Axes: padAxes, Buttons: padButtons,
	})
	if err != nil {
		return nil, err
	}

	// Attach the radio beside it, or neither.
	v.radio.id, v.radio.js, err = lib.AttachVirtual(sdl.VirtualJoystick{
		Name: "Modlock virtual radio", Axes: radioAxes, Buttons: radioButtons, Hats: radioHats,
	})
	if err != nil {
		lib.DetachVirtual(v.pad.id, v.pad.js)
		return nil, err
	}
	return v, nil
}

// detach closes and detaches the devices.
func (v *virtualDevices) detach() {
	v.lib.DetachVirtual(v.pad.id, v.pad.js)
	v.lib.DetachVirtual(v.radio.id, v.radio.js)
}

// set moves every input to its value at now, which SDL reports at its next
// update.
func (v *virtualDevices) set(now time.Time) {
	// Trace the clock on the pad's left x, and circle the other sticks.
	ms := now.UnixMilli()
	phase := float64(now.UnixNano()%int64(virtualPeriod)) / float64(time.Second)
	turn := 2 * math.Pi * float64(now.UnixNano()%int64(virtualTurn)) / float64(virtualTurn)
	lib := v.lib
	lib.SetJoystickVirtualAxis(v.pad.js, 0, axisValue(phase-1))
	lib.SetJoystickVirtualAxis(v.pad.js, 1, axisValue(math.Sin(turn)))
	lib.SetJoystickVirtualAxis(v.pad.js, 2, axisValue(math.Cos(turn)))
	lib.SetJoystickVirtualAxis(v.pad.js, 3, axisValue(-math.Sin(turn)))

	// Ramp the triggers, and tap the south button once a quarter second.
	ramp := float64(ms%millisPerSecond) / millisPerSecond
	lib.SetJoystickVirtualAxis(v.pad.js, 4, axisValue(ramp))
	lib.SetJoystickVirtualAxis(v.pad.js, 5, axisValue(ramp))
	quarter := ms / virtualTapMillis
	switch {
	case quarter != v.tap:
		v.tap, v.tapped = quarter, true
		lib.SetJoystickVirtualButton(v.pad.js, 0, true)
	case v.tapped:
		v.tapped = false
		lib.SetJoystickVirtualButton(v.pad.js, 0, false)
	}

	// Wave the radio's axes, hold one button a second, and turn its hat.
	for k := range radioAxes {
		lib.SetJoystickVirtualAxis(v.radio.js, int32(k), axisValue(math.Sin(turn+float64(k)*2*math.Pi/radioAxes)))
	}
	second := (ms / millisPerSecond) % radioButtons
	for k := range int64(radioButtons) {
		lib.SetJoystickVirtualButton(v.radio.js, int32(k), k == second)
	}
	lib.SetJoystickVirtualHat(v.radio.js, 0, uint8(1)<<second)
}

// axisValue scales x from -1 to 1 to an SDL axis value.
func axisValue(x float64) int16 {
	return int16(math.Round(max(-1, min(1, x)) * sdl.AxisMax))
}
