package controllers

import (
	"math"
	"slices"
	"strings"
	"time"

	pb "github.com/paralin/modlock/src/wasm/controllers"
)

// CommandAxes counts the command axes a binding drives, CommandAxis 1 to 4.
const CommandAxes = 4

// hatDirections masks a hat's four direction bits.
const hatDirections = 0xF

// Command is a command binding applied to one state of its device: the
// values and button bits a host application carries in the player's user
// commands.
type Command struct {
	// Axes holds each command axis's value, -1 to 1, at CommandAxis - 1.
	Axes [CommandAxes]float32
	// Bound has bit CommandAxis - 1 set for each axis the binding drives.
	Bound uint8
	// Buttons holds the button bits held now.
	Buttons uint64
	// Mask holds every bit the binding's buttons drive, so a bit in Mask but
	// not Buttons is released.
	Mask uint64
	// Marker is the binding's marker, the bits a command carries whenever
	// the binding applies, apart from its buttons.
	Marker uint64
	// At is when the reader read the state, with a monotonic reading.
	At time.Time
}

// CommandSink receives each command a reader computes, at least every
// Heartbeat while it holds a binding, and nil once it has none to give: no
// binding, no device that matches it, an unfocused game, or a stopped
// reader. It runs on the reader's thread, so it returns quickly.
type CommandSink func(*Command)

// binder applies one binding, keeping the latch of each threshold button.
type binder struct {
	// binding is the binding applied.
	binding *pb.CommandBinding
	// held is each button entry's latch, used by threshold entries.
	held []bool
}

// newBinder returns a binder for binding, with every threshold released.
func newBinder(binding *pb.CommandBinding) *binder {
	return &binder{binding: binding, held: make([]bool, len(binding.GetButtons()))}
}

// fits reports whether the device info has every input the binding reads.
func (b *binder) fits(info *pb.ControllerInfo) bool {
	for _, axis := range b.axes() {
		if !axisFits(info, axis.Raw, axis.Gamepad) {
			return false
		}
	}
	for _, button := range b.binding.GetButtons() {
		if !buttonFits(info, button) {
			return false
		}
	}
	return true
}

// picks reports whether the binding takes the device info: the one its guid
// names, or any that fits when it names none.
func (b *binder) picks(info *pb.ControllerInfo) bool {
	guid := b.binding.GetGuid()
	return (guid == "" || strings.EqualFold(guid, info.GetGuid())) && b.fits(info)
}

// command applies the binding to st, its device's state read at at.
func (b *binder) command(st *pb.ControllerState, at time.Time) *Command {
	// Drive each bound axis.
	cmd := &Command{Marker: b.binding.GetMarker(), At: at}
	for _, axis := range b.axes() {
		v := readAxis(st, axis.Raw, axis.Gamepad)
		if axis.GetInvert() {
			v = -v
		}
		i := axis.GetAxis() - 1
		cmd.Axes[i] = v
		cmd.Bound |= 1 << i
	}

	// Hold each button's bits while its input is held.
	for i, button := range b.binding.GetButtons() {
		source := sourceOf(button)
		if source == sourceNone {
			continue
		}
		cmd.Mask |= button.GetBits()
		if b.pressed(i, button, source, st) {
			cmd.Buttons |= button.GetBits()
		}
	}
	return cmd
}

// pressed reports whether button entry i, which reads source, is held in st,
// moving a threshold's latch.
func (b *binder) pressed(i int, button *pb.ButtonBinding, source buttonSource, st *pb.ControllerState) bool {
	switch source {
	case sourceRaw:
		buttons := st.GetButtons()
		return int(button.GetRaw()) < len(buttons) && buttons[button.GetRaw()]
	case sourceGamepad:
		return slices.Contains(st.GetGamepad().GetHeld(), button.GetGamepad())
	case sourceHat:
		hats := st.GetHats()
		hat := button.GetHat()
		return int(hat.GetHat()) < len(hats) && hats[hat.GetHat()]&hat.GetMask() != 0
	}
	threshold := button.GetThreshold()
	b.held[i] = latch(b.held[i], threshold, readAxis(st, threshold.Raw, threshold.Gamepad))
	return b.held[i]
}

// latch returns a threshold button's next state from held, its state, and
// v, the axis now: it goes down once v reaches the threshold on its side,
// and up only once v is back past the threshold by the hysteresis.
func latch(held bool, t *pb.AxisThreshold, v float32) bool {
	// Measure how far v lies on the threshold's holding side.
	past := v - t.GetThreshold()
	if t.GetDirection() == pb.ThresholdDirection_THRESHOLD_DIRECTION_BELOW {
		past = -past
	}
	if held {
		return past > -t.GetHysteresis()
	}
	return past >= 0
}

// axes returns the binding's valid axis entries, the first for each command
// axis.
func (b *binder) axes() []*pb.AxisBinding {
	var seen uint8
	var out []*pb.AxisBinding
	for _, axis := range b.binding.GetAxes() {
		i := axis.GetAxis() - 1
		if i < 0 || i >= CommandAxes || seen&(1<<i) != 0 || !axisSourceValid(axis.Raw, axis.Gamepad) {
			continue
		}
		seen |= 1 << i
		out = append(out, axis)
	}
	return out
}

// buttonSource is the kind of input a button entry reads.
type buttonSource uint8

const (
	// sourceNone is an entry the binder ignores.
	sourceNone buttonSource = iota
	// sourceRaw is a raw button.
	sourceRaw
	// sourceGamepad is a button of the gamepad layer.
	sourceGamepad
	// sourceThreshold is an axis past a threshold.
	sourceThreshold
	// sourceHat is a hat direction.
	sourceHat
)

// sourceOf returns the kind of input a button entry reads, or sourceNone unless
// the entry has exactly one valid source and some bits, as the host checks
// before it sends one.
func sourceOf(button *pb.ButtonBinding) buttonSource {
	// Find the one source set. Each is an optional field, whose presence is what
	// chooses it.
	source := sourceNone
	for kind, set := range [...]bool{
		sourceRaw:       button.Raw != nil,
		sourceGamepad:   button.Gamepad != nil,
		sourceThreshold: button.Threshold != nil,
		sourceHat:       button.Hat != nil,
	} {
		if set && source != sourceNone {
			return sourceNone
		}
		if set {
			source = buttonSource(kind)
		}
	}

	// Ignore an entry without bits, or whose source names no input.
	if button.GetBits() == 0 || !sourceNamesInput(button, source) {
		return sourceNone
	}
	return source
}

// sourceNamesInput reports whether the button entry's source, the only one
// set, names an input a device may have.
func sourceNamesInput(button *pb.ButtonBinding, source buttonSource) bool {
	switch source {
	case sourceGamepad:
		_, named := pb.GamepadButton_name[int32(button.GetGamepad())]
		return named && button.GetGamepad() != pb.GamepadButton_GAMEPAD_BUTTON_UNKNOWN
	case sourceHat:
		return button.GetHat().GetMask()&hatDirections != 0
	case sourceThreshold:
		t := button.GetThreshold()
		direction := t.GetDirection() == pb.ThresholdDirection_THRESHOLD_DIRECTION_ABOVE ||
			t.GetDirection() == pb.ThresholdDirection_THRESHOLD_DIRECTION_BELOW
		return direction && axisSourceValid(t.Raw, t.Gamepad) &&
			!math.IsNaN(float64(t.GetThreshold())) && !math.IsNaN(float64(t.GetHysteresis()))
	}
	return true
}

// buttonFits reports whether the device info has the input the button entry
// reads. Every device fits an entry the binder ignores.
func buttonFits(info *pb.ControllerInfo, button *pb.ButtonBinding) bool {
	switch sourceOf(button) {
	case sourceRaw:
		return button.GetRaw() < info.GetButtons()
	case sourceGamepad:
		return info.GetGamepad()
	case sourceThreshold:
		return axisFits(info, button.GetThreshold().Raw, button.GetThreshold().Gamepad)
	case sourceHat:
		return button.GetHat().GetHat() < info.GetHats()
	}
	return true
}

// axisSourceValid reports whether exactly one of raw and a named gamepad
// axis is set.
func axisSourceValid(raw *uint32, gamepad *pb.GamepadAxis) bool {
	if gamepad == nil {
		return raw != nil
	}
	return raw == nil && *gamepad > pb.GamepadAxis_GAMEPAD_AXIS_UNKNOWN && *gamepad <= pb.GamepadAxis_GAMEPAD_AXIS_RIGHT_TRIGGER
}

// axisFits reports whether the device info has the axis: raw, or gamepad
// when raw is nil.
func axisFits(info *pb.ControllerInfo, raw *uint32, gamepad *pb.GamepadAxis) bool {
	if raw != nil {
		return *raw < info.GetAxes()
	}
	return info.GetGamepad()
}

// readAxis reads an axis from st, clamped to -1 to 1, and 0 when st lacks
// it.
func readAxis(st *pb.ControllerState, raw *uint32, gamepad *pb.GamepadAxis) float32 {
	var v float32
	switch {
	case raw != nil:
		if axes := st.GetAxes(); int(*raw) < len(axes) {
			v = axes[*raw]
		}
	case gamepad != nil:
		pad := st.GetGamepad()
		v = [...]float32{
			0, pad.GetLeftX(), pad.GetLeftY(), pad.GetRightX(), pad.GetRightY(),
			pad.GetLeftTrigger(), pad.GetRightTrigger(),
		}[*gamepad]
	}
	if math.IsNaN(float64(v)) {
		return 0
	}
	return max(-1, min(1, v))
}
