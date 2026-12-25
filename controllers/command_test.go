package controllers

import (
	"math"
	"testing"
	"time"

	pb "github.com/paralin/modlock/src/wasm/controllers"
)

// TestCommandMapsAxesAndButtons applies a radio's binding: raw channels to
// the four command axes with one inverted, a switch channel read as arm, a
// raw button and a hat direction.
func TestCommandMapsAxesAndButtons(t *testing.T) {
	binding := &pb.CommandBinding{
		Axes: []*pb.AxisBinding{
			{Axis: pb.CommandAxis_COMMAND_AXIS_FORWARD, Raw: new(uint32(0))},
			{Axis: pb.CommandAxis_COMMAND_AXIS_LEFT, Raw: new(uint32(1)), Invert: new(true)},
			{Axis: pb.CommandAxis_COMMAND_AXIS_UP, Raw: new(uint32(2))},
			{Axis: pb.CommandAxis_COMMAND_AXIS_ROLL, Raw: new(uint32(3))},
			// A second entry for an axis is ignored.
			{Axis: pb.CommandAxis_COMMAND_AXIS_ROLL, Raw: new(uint32(4))},
		},
		Buttons: []*pb.ButtonBinding{
			{Bits: 0x40, Threshold: &pb.AxisThreshold{Raw: new(uint32(5)), Direction: pb.ThresholdDirection_THRESHOLD_DIRECTION_ABOVE, Threshold: 0.5, Hysteresis: new(float32(0.2))}},
			{Bits: 0x1000, Raw: new(uint32(1))},
			{Bits: 0x8, Hat: &pb.HatPosition{Hat: 0, Mask: 1}},
		},
		Marker: new(uint64(1 << 41)),
	}
	b := newBinder(binding)
	radio := &pb.ControllerInfo{Axes: 8, Buttons: 2, Hats: 1}
	if !b.picks(radio) || b.picks(&pb.ControllerInfo{Axes: 4, Buttons: 2, Hats: 1}) {
		t.Fatal("binding must pick only a device with every input it reads")
	}

	at := time.Now()
	st := &pb.ControllerState{Axes: []float32{0.25, 0.5, -1, 0.75, -0.75, 1, 0, 0}, Buttons: []bool{false, true}, Hats: []uint32{3}}
	cmd := b.command(st, at)
	want := [CommandAxes]float32{0.25, -0.5, -1, 0.75}
	if cmd.Axes != want || cmd.Bound != 0xf || !cmd.At.Equal(at) {
		t.Fatalf("axes = %v bound %x; want %v", cmd.Axes, cmd.Bound, want)
	}
	if cmd.Buttons != 0x40|0x1000|0x8 || cmd.Mask != 0x40|0x1000|0x8 || cmd.Marker != 1<<41 {
		t.Fatalf("buttons = %x mask %x marker %x", cmd.Buttons, cmd.Mask, cmd.Marker)
	}

	// Released inputs leave only the marker held.
	st = &pb.ControllerState{Axes: make([]float32, 8), Buttons: make([]bool, 2), Hats: []uint32{4}}
	if cmd = b.command(st, at); cmd.Buttons != 0 || cmd.Marker != 1<<41 {
		t.Fatalf("released buttons = %x", cmd.Buttons)
	}
}

// TestSourceOf ignores an entry with no source or several, without bits, or
// whose source names no input.
func TestSourceOf(t *testing.T) {
	above := pb.ThresholdDirection_THRESHOLD_DIRECTION_ABOVE
	nan := float32(math.NaN())
	for name, test := range map[string]struct {
		button *pb.ButtonBinding
		want   buttonSource
	}{
		"raw":               {&pb.ButtonBinding{Bits: 1, Raw: new(uint32(0))}, sourceRaw},
		"gamepad":           {&pb.ButtonBinding{Bits: 1, Gamepad: new(pb.GamepadButton_GAMEPAD_BUTTON_SOUTH)}, sourceGamepad},
		"threshold":         {&pb.ButtonBinding{Bits: 1, Threshold: &pb.AxisThreshold{Raw: new(uint32(0)), Direction: above}}, sourceThreshold},
		"hat":               {&pb.ButtonBinding{Bits: 1, Hat: &pb.HatPosition{Mask: 1}}, sourceHat},
		"no bits":           {&pb.ButtonBinding{Raw: new(uint32(0))}, sourceNone},
		"no source":         {&pb.ButtonBinding{Bits: 1}, sourceNone},
		"two sources":       {&pb.ButtonBinding{Bits: 1, Raw: new(uint32(0)), Hat: &pb.HatPosition{Mask: 1}}, sourceNone},
		"an empty second":   {&pb.ButtonBinding{Bits: 1, Raw: new(uint32(0)), Hat: &pb.HatPosition{}}, sourceNone},
		"unknown gamepad":   {&pb.ButtonBinding{Bits: 1, Gamepad: new(pb.GamepadButton_GAMEPAD_BUTTON_UNKNOWN)}, sourceNone},
		"unnamed gamepad":   {&pb.ButtonBinding{Bits: 1, Gamepad: new(pb.GamepadButton(999))}, sourceNone},
		"no hat direction":  {&pb.ButtonBinding{Bits: 1, Hat: &pb.HatPosition{Mask: 0x10}}, sourceNone},
		"no threshold side": {&pb.ButtonBinding{Bits: 1, Threshold: &pb.AxisThreshold{Raw: new(uint32(0))}}, sourceNone},
		"no threshold axis": {&pb.ButtonBinding{Bits: 1, Threshold: &pb.AxisThreshold{Direction: above}}, sourceNone},
		"no threshold":      {&pb.ButtonBinding{Bits: 1, Threshold: &pb.AxisThreshold{Raw: new(uint32(0)), Direction: above, Threshold: nan}}, sourceNone},
	} {
		if got := sourceOf(test.button); got != test.want {
			t.Errorf("%s reads source %d, want %d", name, got, test.want)
		}
	}
}

// TestBinderPicksADeviceWithEveryInput passes over a device that lacks the one
// input a binding reads, and holds a button only while the device has it.
func TestBinderPicksADeviceWithEveryInput(t *testing.T) {
	// Name each input with a device that has it and a state that holds it.
	leftX := new(pb.GamepadAxis_GAMEPAD_AXIS_LEFT_X)
	above := pb.ThresholdDirection_THRESHOLD_DIRECTION_ABOVE
	south := pb.GamepadButton_GAMEPAD_BUTTON_SOUTH
	for name, test := range map[string]struct {
		button *pb.ButtonBinding
		has    *pb.ControllerInfo
		held   *pb.ControllerState
	}{
		"raw":     {&pb.ButtonBinding{Bits: 1, Raw: new(uint32(2))}, &pb.ControllerInfo{Buttons: 3}, &pb.ControllerState{Buttons: []bool{false, false, true}}},
		"hat":     {&pb.ButtonBinding{Bits: 1, Hat: &pb.HatPosition{Hat: 1, Mask: 4}}, &pb.ControllerInfo{Hats: 2}, &pb.ControllerState{Hats: []uint32{0, 6}}},
		"gamepad": {&pb.ButtonBinding{Bits: 1, Gamepad: new(south)}, &pb.ControllerInfo{Gamepad: true}, &pb.ControllerState{Gamepad: &pb.Gamepad{Held: []pb.GamepadButton{south}}}},
		"stick": {
			&pb.ButtonBinding{Bits: 1, Threshold: &pb.AxisThreshold{Gamepad: leftX, Direction: above, Threshold: 0.5}},
			&pb.ControllerInfo{Gamepad: true}, &pb.ControllerState{Gamepad: &pb.Gamepad{LeftX: 1}},
		},
		"axis": {
			&pb.ButtonBinding{Bits: 1, Threshold: &pb.AxisThreshold{Raw: new(uint32(1)), Direction: above, Threshold: 0.5}},
			&pb.ControllerInfo{Axes: 2}, &pb.ControllerState{Axes: []float32{0, 1}},
		},
	} {
		// The empty device has nothing, and its state holds nothing.
		b := newBinder(&pb.CommandBinding{Buttons: []*pb.ButtonBinding{test.button}})
		if !b.picks(test.has) || b.picks(&pb.ControllerInfo{}) {
			t.Errorf("a binding of a %s picks the wrong device", name)
		}
		if b.command(&pb.ControllerState{}, time.Time{}).Buttons != 0 || b.command(test.held, time.Time{}).Buttons != 1 {
			t.Errorf("a bound %s is held wrongly", name)
		}
	}
	if !newBinder(&pb.CommandBinding{Buttons: []*pb.ButtonBinding{{Bits: 1}}}).picks(&pb.ControllerInfo{}) {
		t.Error("an entry the binder ignores keeps a device from being picked")
	}
}

// TestReadAxis clamps what it reads, and rests where the state lacks the axis
// or holds no number.
func TestReadAxis(t *testing.T) {
	st := &pb.ControllerState{Axes: []float32{2, -2, float32(math.NaN())}, Gamepad: &pb.Gamepad{RightTrigger: 0.5}}
	for axis, want := range []float32{1, -1, 0, 0} {
		if got := readAxis(st, new(uint32(axis)), nil); got != want {
			t.Errorf("raw axis %d reads %v, want %v", axis, got, want)
		}
	}
	if got := readAxis(st, nil, new(pb.GamepadAxis_GAMEPAD_AXIS_RIGHT_TRIGGER)); got != 0.5 {
		t.Errorf("the right trigger reads %v, want 0.5", got)
	}
}

// TestThresholdIgnoresNoise holds a switch channel at its threshold with
// noise smaller than the hysteresis: the bit sets on the first crossing and
// never toggles, and clears only once the switch moves away.
func TestThresholdIgnoresNoise(t *testing.T) {
	for _, direction := range []pb.ThresholdDirection{pb.ThresholdDirection_THRESHOLD_DIRECTION_ABOVE, pb.ThresholdDirection_THRESHOLD_DIRECTION_BELOW} {
		sign := float32(1)
		if direction == pb.ThresholdDirection_THRESHOLD_DIRECTION_BELOW {
			sign = -1
		}
		b := newBinder(&pb.CommandBinding{Buttons: []*pb.ButtonBinding{{
			Bits:      0x40,
			Threshold: &pb.AxisThreshold{Raw: new(uint32(6)), Direction: direction, Threshold: sign * 0.5, Hysteresis: new(float32(0.1))},
		}}})
		held := func(v float32) bool {
			axes := make([]float32, 7)
			axes[6] = sign * v
			return b.command(&pb.ControllerState{Axes: axes}, time.Now()).Buttons&0x40 != 0
		}

		// Noise below the threshold leaves it released.
		for _, v := range []float32{0.49, 0.45, 0.499, 0.41} {
			if held(v) {
				t.Fatalf("%v: held at %v before reaching the threshold", direction, v)
			}
		}

		// Noise around the threshold, within the hysteresis, holds it after
		// the first crossing.
		toggles, last := 0, false
		for i := range 200 {
			noise := float32(i%7-3) * 0.03
			if h := held(0.5 + noise); h != last {
				toggles++
				last = h
			}
		}
		if toggles != 1 || !last {
			t.Fatalf("%v: %d toggles at the threshold, held %v; want one, held", direction, toggles, last)
		}

		// Back past the hysteresis it releases, and stays released.
		if held(0.39) || held(0.45) {
			t.Fatalf("%v: still held past the hysteresis", direction)
		}
	}
}

// TestCommandFollowsDevice binds by guid, keeps the picked device while a
// second one attaches, and gives nothing while unfocused or without a
// matching device.
func TestCommandFollowsDevice(t *testing.T) {
	binding := &pb.CommandBinding{
		Guid: new("0300abcd"),
		Axes: []*pb.AxisBinding{{Axis: pb.CommandAxis_COMMAND_AXIS_UP, Gamepad: new(pb.GamepadAxis_GAMEPAD_AXIS_LEFT_TRIGGER)}},
	}
	pad := func(id uint32, guid string, trigger float32) *device {
		return &device{
			info: &pb.ControllerInfo{Id: id, Guid: guid, Gamepad: true},
			sent: &pb.ControllerState{Id: id, Gamepad: &pb.Gamepad{LeftTrigger: trigger}},
		}
	}
	s := &stream{devices: map[uint32]*device{1: pad(1, "ffff", 0.1)}, focused: true}
	if s.command(binding, time.Now()) != nil {
		t.Fatal("a device of another guid was bound")
	}
	s.devices[2] = pad(2, "0300ABCD", 0.75)
	if cmd := s.command(binding, time.Now()); cmd == nil || cmd.Axes[2] != 0.75 || cmd.Bound != 1<<2 {
		t.Fatalf("command = %v", cmd)
	}
	s.focused = false
	if s.command(binding, time.Now()) != nil {
		t.Fatal("an unfocused game gave a command")
	}
	s.focused = true
	delete(s.devices, 2)
	if s.command(binding, time.Now()) != nil {
		t.Fatal("an unplugged device gave a command")
	}
	if s.command(nil, time.Now()) != nil {
		t.Fatal("no binding gave a command")
	}
}
