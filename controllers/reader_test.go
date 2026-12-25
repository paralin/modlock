package controllers

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/paralin/modlock/controllers/internal/sdl"
	pb "github.com/paralin/modlock/src/wasm/controllers"
)

// testSDL returns the loaded library, skipping the test when SDL3 is not
// installed, with the joystick layers started on the test's locked thread.
func testSDL(t *testing.T) *sdl.Lib {
	t.Helper()
	r, err := Open(nil)
	if errors.Is(err, ErrUnavailable) {
		t.Skip("SDL3 is not installed")
	}
	if err != nil {
		t.Fatal(err)
	}
	return r.lib
}

// attachVirtual attaches a virtual device until the test ends, and returns its
// id and the handle the test sets its inputs through.
func attachVirtual(t *testing.T, lib *sdl.Lib, device sdl.VirtualJoystick) (uint32, uintptr) {
	t.Helper()
	id, js, err := lib.AttachVirtual(device)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lib.DetachVirtual(id, js) })
	return id, js
}

// changed returns the state of id in frame, or nil.
func changed(frame *pb.ControllerFrame, id uint32) *pb.ControllerState {
	for _, st := range frame.GetChanged() {
		if st.GetId() == id {
			return st
		}
	}
	return nil
}

// testDevice is an attached virtual device.
type testDevice struct {
	// id is the device's joystick id.
	id uint32
	// js moves the device's inputs.
	js uintptr
}

// testStream is a stream that has opened a virtual gamepad and an eight-axis
// virtual joystick, as the reader does.
type testStream struct {
	*stream
	// pad is the gamepad.
	pad testDevice
	// radio is the joystick.
	radio testDevice
}

// openTestStream returns a stream of two virtual devices, on the test's locked
// thread until the test ends.
func openTestStream(t *testing.T) *testStream {
	// Start SDL on this thread.
	t.Helper()
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	lib := testSDL(t)
	if !lib.InitSubSystem(sdl.InitReader) {
		t.Fatal(lib.GetError())
	}
	t.Cleanup(func() { lib.QuitSubSystem(sdl.InitReader) })

	// Attach the two devices and open them.
	s := &testStream{stream: &stream{lib: lib, log: slog.Default(), devices: make(map[uint32]*device)}}
	s.pad.id, s.pad.js = attachVirtual(t, lib, sdl.VirtualJoystick{Name: "modlock test pad", Gamepad: true, Axes: 6, Buttons: 15})
	s.radio.id, s.radio.js = attachVirtual(t, lib, sdl.VirtualJoystick{Name: "modlock test radio", Axes: 8, Buttons: 4, Hats: 1})
	t.Cleanup(s.closeAll)
	s.attach(s.pad.id)
	s.attach(s.radio.id)
	s.pump()
	return s
}

// pump applies SDL's pending device updates.
func (s *testStream) pump() {
	var ev sdl.Event
	s.lib.Drain(&ev, s.event)
}

// moveRadio moves the radio's last axis to value.
func (s *testStream) moveRadio(value int16) {
	s.lib.SetJoystickVirtualAxis(s.radio.js, 7, value)
	s.pump()
}

// TestStreamSendsFullThenChanges lists both devices whole in the first frame of
// an epoch, then only the moved one, and nothing when neither moved.
func TestStreamSendsFullThenChanges(t *testing.T) {
	// The first frame of an epoch lists both devices and their states.
	s := openTestStream(t)
	t0 := time.Now()
	full := s.frame(1, t0)
	if !full.GetFull() || full.GetEpoch() != 1 || len(full.GetAdded()) != 2 || len(full.GetChanged()) != 2 {
		t.Fatalf("first frame: %v", full)
	}
	byID := map[uint32]*pb.ControllerInfo{}
	for _, info := range full.GetAdded() {
		byID[info.GetId()] = info
	}
	if pad := byID[s.pad.id]; !pad.GetGamepad() || pad.GetAxes() != 6 || pad.GetName() != "modlock test pad" || len(pad.GetGuid()) != 32 {
		t.Fatalf("pad info: %v", pad)
	}
	if radio := byID[s.radio.id]; radio.GetGamepad() || radio.GetAxes() != 8 || radio.GetHats() != 1 {
		t.Fatalf("radio info: %v", radio)
	}

	// Nothing is due before the interval, nor after it with nothing changed.
	if f := s.frame(1, t0.Add(MinInterval/2)); f != nil {
		t.Fatalf("frame inside the interval: %v", f)
	}
	if f := s.frame(1, t0.Add(2*MinInterval)); f != nil {
		t.Fatalf("frame with no change: %v", f)
	}

	// A moved radio channel sends the radio alone.
	s.moveRadio(16384)
	moved := s.frame(1, t0.Add(3*MinInterval))
	st := changed(moved, s.radio.id)
	if moved.GetFull() || len(moved.GetChanged()) != 1 || st == nil || st.GetAxes()[7] < 0.49 || st.GetAxes()[7] > 0.51 {
		t.Fatalf("moved frame: %v", moved)
	}

	// A heartbeat goes with no change once Heartbeat passes.
	if beat := s.frame(1, t0.Add(3*MinInterval+Heartbeat)); beat == nil || len(beat.GetChanged())+len(beat.GetAdded()) != 0 {
		t.Fatalf("heartbeat: %v", beat)
	}
}

// TestStreamSendsEdgesOnce sends a tap between two frames as a press and a
// release, raw and on the gamepad layer, while the button is no longer held,
// and drops an edge a new epoch overtakes.
func TestStreamSendsEdgesOnce(t *testing.T) {
	// Tap the pad's south button between two frames.
	s := openTestStream(t)
	t0 := time.Now()
	s.frame(1, t0)
	for _, down := range []bool{true, false} {
		s.lib.SetJoystickVirtualButton(s.pad.js, 0, down)
		s.pump()
	}
	tap := changed(s.frame(1, t0.Add(MinInterval)), s.pad.id)
	if tap == nil || !slices.Equal(tap.GetPressed(), []uint32{0}) || !slices.Equal(tap.GetReleased(), []uint32{0}) ||
		!slices.Equal(tap.GetGamepad().GetPressed(), []pb.GamepadButton{pb.GamepadButton_GAMEPAD_BUTTON_SOUTH}) ||
		!slices.Equal(tap.GetGamepad().GetReleased(), []pb.GamepadButton{pb.GamepadButton_GAMEPAD_BUTTON_SOUTH}) ||
		len(tap.GetGamepad().GetHeld()) != 0 || tap.GetButtons()[0] {
		t.Fatalf("tap: %v", tap)
	}

	// A new epoch lists everything again and drops edges from the old epoch.
	s.moveRadio(16384)
	s.devices[s.pad.id].edge(0, true, false)
	again := s.frame(2, t0.Add(time.Second))
	if !again.GetFull() || len(again.GetAdded()) != 2 || len(again.GetChanged()) != 2 || changed(again, s.radio.id).GetAxes()[7] < 0.49 {
		t.Fatalf("new epoch: %v", again)
	}
	if len(changed(again, s.pad.id).GetPressed()) != 0 {
		t.Fatal("a full epoch replayed an old edge")
	}
	if repeat := s.frame(2, t0.Add(time.Second+Heartbeat)); repeat != nil && len(repeat.GetChanged()) != 0 {
		t.Fatal("a later frame replayed state or edges")
	}
}

// TestStreamListsRemoved lists a detached device in the next frame, once.
func TestStreamListsRemoved(t *testing.T) {
	s := openTestStream(t)
	t0 := time.Now()
	s.frame(1, t0)
	s.detach(s.radio.id)
	s.detach(s.radio.id)
	gone := s.frame(1, t0.Add(MinInterval))
	if !slices.Equal(gone.GetRemoved(), []uint32{s.radio.id}) || len(gone.GetAdded()) != 0 {
		t.Fatalf("detached: %v", gone)
	}
	if beat := s.frame(1, t0.Add(MinInterval+Heartbeat)); len(beat.GetRemoved()) != 0 {
		t.Fatalf("the device was removed again: %v", beat)
	}
}

// TestStepGivesCommands passes on a command with each frame, and between frames
// once an input moves, and stops at a frame that is not sent.
func TestStepGivesCommands(t *testing.T) {
	// Bind the radio's last axis, and count the frames.
	s := openTestStream(t)
	binding := &pb.CommandBinding{Axes: []*pb.AxisBinding{{Axis: pb.CommandAxis_COMMAND_AXIS_FORWARD, Raw: new(uint32(7))}}}
	var commands []*Command
	frames := 0
	send := func(*pb.ControllerFrame) error { frames++; return nil }
	step := func(epoch uint32) {
		t.Helper()
		if err := s.step(epoch, binding, send, func(cmd *Command) { commands = append(commands, cmd) }); err != nil {
			t.Fatal(err)
		}
	}

	// Without a want there is neither, and the first want brings both.
	step(0)
	if frames != 0 || len(commands) != 0 {
		t.Fatalf("an unwatched reader sent %d frames and %d commands", frames, len(commands))
	}
	step(1)
	if frames != 1 || len(commands) != 1 || commands[0].Axes[0] != 0 {
		t.Fatalf("a want brought %d frames and the commands %v", frames, commands)
	}

	// A move inside the interval gives a command read live, and no frame.
	s.last = time.Now().Add(time.Hour)
	step(1)
	s.moveRadio(32767)
	step(1)
	if frames != 1 || len(commands) != 2 || commands[1].Axes[0] != 1 {
		t.Fatalf("a move brought %d frames and the commands %v", frames, commands)
	}

	// A frame that is not sent ends the step with its error.
	broken := errors.New("send failed")
	err := s.step(2, binding, func(*pb.ControllerFrame) error { return broken }, func(*Command) { t.Error("gave a command after a failed frame") })
	if !errors.Is(err, broken) {
		t.Fatalf("a failed frame gave %v", err)
	}
}

// TestRunFollowsHotplugAndStops runs the reader, sees a device attached
// while it runs announced, and sees Run return once its context ends.
func TestRunFollowsHotplugAndStops(t *testing.T) {
	lib := testSDL(t)
	if !lib.InitSubSystem(sdl.InitReader) {
		t.Fatal(lib.GetError())
	}
	t.Cleanup(func() { lib.QuitSubSystem(sdl.InitReader) })
	r := &Reader{lib: lib, log: slog.Default()}
	r.Want(1, nil)

	// Run the reader, handing each frame to the test.
	ctx, cancel := context.WithCancel(context.Background())
	frames := make(chan *pb.ControllerFrame, 64)
	done := make(chan error, 1)
	go func() {
		done <- r.Run(ctx, func(f *pb.ControllerFrame) error {
			select {
			case frames <- f:
			case <-ctx.Done():
			}
			return nil
		}, nil)
	}()
	next := func() *pb.ControllerFrame {
		select {
		case f := <-frames:
			return f
		case <-time.After(2 * time.Second):
			t.Fatal("no frame")
			return nil
		}
	}
	if first := next(); !first.GetFull() {
		t.Fatalf("first frame: %v", first)
	}

	// A device attached while the reader runs is announced.
	id, _ := attachVirtual(t, lib, sdl.VirtualJoystick{Name: "modlock hotplug pad", Gamepad: true, Axes: 6, Buttons: 15})
	deadline := time.Now().Add(2 * time.Second)
	for !slices.ContainsFunc(next().GetAdded(), func(i *pb.ControllerInfo) bool { return i.GetId() == id }) {
		if time.Now().After(deadline) {
			t.Fatal("hotplugged device not announced")
		}
	}

	// Ending the context ends Run.
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop")
	}
}

// TestRunStreamsVirtualDevices runs the reader with VirtualEnv set and
// decodes the virtual gamepad's clock axis to within a few frames of now.
func TestRunStreamsVirtualDevices(t *testing.T) {
	lib := testSDL(t)
	t.Setenv(VirtualEnv, "1")
	r := &Reader{lib: lib, log: slog.Default()}
	r.Want(1, nil)

	// Run the reader until the pad's clock axis has been read.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	names := map[uint32]string{}
	var skew time.Duration
	decoded := false
	err := r.Run(ctx, func(f *pb.ControllerFrame) error {
		for _, info := range f.GetAdded() {
			names[info.GetId()] = info.GetName()
		}
		for _, st := range f.GetChanged() {
			if names[st.GetId()] != "Modlock virtual gamepad" {
				continue
			}

			// The axis is (t mod 2 s) / 1 s - 1.
			now := time.Now()
			read := (float64(st.GetGamepad().GetLeftX()) + 1) * float64(time.Second)
			skew, decoded = (time.Duration(now.UnixNano()%int64(virtualPeriod))-time.Duration(read)+virtualPeriod)%virtualPeriod, true
			cancel()
		}
		return nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(slices.Collect(maps.Values(names)), "Modlock virtual radio") || !decoded {
		t.Fatalf("devices %v, skew %v", names, skew)
	}
	if skew > MinInterval {
		t.Fatalf("clock axis is %v behind", skew)
	}
}
