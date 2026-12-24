package controllers

import (
	"testing"
	"time"

	pb "github.com/paralin/modlock/src/wasm/controllers"
)

// ptr returns a pointer to v, for the binding's optional fields.
func ptr[T any](v T) *T {
	return &v
}

// TestCommandMapsAxesAndButtons applies a radio's binding: raw channels to
// the four command axes with one inverted, a switch channel read as arm, a
// raw button and a hat direction.
func TestCommandMapsAxesAndButtons(t *testing.T) {
	binding := &pb.CommandBinding{
		Axes: []*pb.AxisBinding{
			{Axis: pb.CommandAxis_COMMAND_AXIS_FORWARD, Raw: ptr[uint32](0)},
			{Axis: pb.CommandAxis_COMMAND_AXIS_LEFT, Raw: ptr[uint32](1), Invert: ptr(true)},
			{Axis: pb.CommandAxis_COMMAND_AXIS_UP, Raw: ptr[uint32](2)},
			{Axis: pb.CommandAxis_COMMAND_AXIS_ROLL, Raw: ptr[uint32](3)},
			// A second entry for an axis is ignored.
			{Axis: pb.CommandAxis_COMMAND_AXIS_ROLL, Raw: ptr[uint32](4)},
		},
		Buttons: []*pb.ButtonBinding{
			{Bits: 0x40, Threshold: &pb.AxisThreshold{Raw: ptr[uint32](5), Direction: pb.ThresholdDirection_THRESHOLD_DIRECTION_ABOVE, Threshold: 0.5, Hysteresis: ptr[float32](0.2)}},
			{Bits: 0x1000, Raw: ptr[uint32](1)},
			{Bits: 0x8, Hat: &pb.HatPosition{Hat: 0, Mask: 1}},
		},
		Marker: ptr[uint64](1 << 41),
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
			Threshold: &pb.AxisThreshold{Raw: ptr[uint32](6), Direction: direction, Threshold: sign * 0.5, Hysteresis: ptr[float32](0.1)},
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
		Guid: ptr("0300abcd"),
		Axes: []*pb.AxisBinding{{Axis: pb.CommandAxis_COMMAND_AXIS_UP, Gamepad: ptr(pb.GamepadAxis_GAMEPAD_AXIS_LEFT_TRIGGER)}},
	}
	pad := func(id uint32, guid string, trigger float32) *device {
		return &device{
			info: &pb.ControllerInfo{Id: id, Guid: guid, Gamepad: true},
			sent: &pb.ControllerState{Id: id, Gamepad: &pb.Gamepad{LeftTrigger: trigger}},
		}
	}
	s := &stream{devices: map[uint32]*device{1: pad(1, "ffff", 0.1)}, focused: true}
	if s.command(binding, time.Now(), false) != nil {
		t.Fatal("a device of another guid was bound")
	}
	s.devices[2] = pad(2, "0300ABCD", 0.75)
	if cmd := s.command(binding, time.Now(), false); cmd == nil || cmd.Axes[2] != 0.75 || cmd.Bound != 1<<2 {
		t.Fatalf("command = %v", cmd)
	}
	s.focused = false
	if s.command(binding, time.Now(), false) != nil {
		t.Fatal("an unfocused game gave a command")
	}
	s.focused = true
	delete(s.devices, 2)
	if s.command(binding, time.Now(), false) != nil {
		t.Fatal("an unplugged device gave a command")
	}
	if s.command(nil, time.Now(), false) != nil {
		t.Fatal("no binding gave a command")
	}
}
