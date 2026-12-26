package controllers

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	pb "github.com/paralin/modlock/src/wasm/controllers"
)

// testSDL returns the loaded library, skipping the test when SDL3 is not
// installed, with the joystick layers started on the test's locked thread.
func testSDL(t *testing.T) *sdlLib {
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

// attachVirtual attaches a virtual device named name and returns its id and
// an open handle the test sets its inputs through.
func attachVirtual(t *testing.T, lib *sdlLib, name string, gamepad bool, axes, buttons, hats uint16) (uint32, uintptr) {
	t.Helper()
	cname := append([]byte(name), 0)
	desc := sdlVirtualJoystickDesc{
		version:  uint32(unsafe.Sizeof(sdlVirtualJoystickDesc{})),
		naxes:    axes,
		nbuttons: buttons,
		nhats:    hats,
		name:     &cname[0],
	}
	if gamepad {
		desc.kind = sdlJoystickTypeGamepad
	}
	id := lib.AttachVirtualJoystick(&desc)
	runtime.KeepAlive(cname)
	if id == 0 {
		t.Fatalf("attach %s: %s", name, lib.GetError())
	}
	js := lib.OpenJoystick(id)
	if js == 0 {
		t.Fatalf("open %s: %s", name, lib.GetError())
	}
	t.Cleanup(func() {
		lib.CloseJoystick(js)
		lib.DetachVirtualJoystick(id)
	})
	return id, js
}

// pump applies SDL's pending device updates to s.
func pump(lib *sdlLib, s *stream) {
	var ev sdlEvent
	for lib.PollEvent(&ev) {
		s.event(&ev)
	}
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

// TestStreamSendsFullThenChanges reads a virtual gamepad and an eight-axis
// virtual joystick: the first frame of an epoch lists both whole, a change
// frame carries only the moved device, a tap between two frames arrives as a
// press and a release, a new epoch lists everything again, and a detached
// device is listed as removed.
func TestStreamSendsFullThenChanges(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	lib := testSDL(t)
	if !lib.InitSubSystem(sdlInitJoystick | sdlInitGamepad) {
		t.Fatal(lib.GetError())
	}
	defer lib.QuitSubSystem(sdlInitJoystick | sdlInitGamepad)

	// Attach the two devices and open them as the reader does.
	padID, padJS := attachVirtual(t, lib, "modlock test pad", true, 6, 15, 0)
	radioID, radioJS := attachVirtual(t, lib, "modlock test radio", false, 8, 4, 1)
	s := &stream{lib: lib, log: slog.Default(), devices: make(map[uint32]*device)}
	defer s.closeAll()
	s.attach(padID)
	s.attach(radioID)
	pump(lib, s)

	// The first frame of an epoch lists both devices and their states.
	t0 := time.Now()
	full := s.frame(1, t0)
	if !full.GetFull() || full.GetEpoch() != 1 || len(full.GetAdded()) != 2 || len(full.GetChanged()) != 2 {
		t.Fatalf("first frame: %v", full)
	}
	byID := map[uint32]*pb.ControllerInfo{}
	for _, info := range full.GetAdded() {
		byID[info.GetId()] = info
	}
	if pad := byID[padID]; !pad.GetGamepad() || pad.GetAxes() != 6 || pad.GetName() != "modlock test pad" || len(pad.GetGuid()) != 32 {
		t.Fatalf("pad info: %v", pad)
	}
	if radio := byID[radioID]; radio.GetGamepad() || radio.GetAxes() != 8 || radio.GetHats() != 1 {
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
	lib.SetJoystickVirtualAxis(radioJS, 7, 16384)
	pump(lib, s)
	moved := s.frame(1, t0.Add(3*MinInterval))
	st := changed(moved, radioID)
	if moved.GetFull() || len(moved.GetChanged()) != 1 || st == nil || st.GetAxes()[7] < 0.49 || st.GetAxes()[7] > 0.51 {
		t.Fatalf("moved frame: %v", moved)
	}

	// A tap between two frames arrives as a press and a release, raw and on
	// the gamepad layer, while the button is no longer held.
	for _, down := range []bool{true, false} {
		lib.SetJoystickVirtualButton(padJS, 0, down)
		pump(lib, s)
	}
	tap := changed(s.frame(1, t0.Add(4*MinInterval)), padID)
	if tap == nil || !slices.Equal(tap.GetPressed(), []uint32{0}) || !slices.Equal(tap.GetReleased(), []uint32{0}) ||
		!slices.Equal(tap.GetGamepad().GetPressed(), []pb.GamepadButton{pb.GamepadButton_GAMEPAD_BUTTON_SOUTH}) ||
		!slices.Equal(tap.GetGamepad().GetReleased(), []pb.GamepadButton{pb.GamepadButton_GAMEPAD_BUTTON_SOUTH}) ||
		len(tap.GetGamepad().GetHeld()) != 0 || tap.GetButtons()[0] {
		t.Fatalf("tap: %v", tap)
	}

	// A heartbeat goes with no change once Heartbeat passes.
	if beat := s.frame(1, t0.Add(4*MinInterval+Heartbeat)); beat == nil || len(beat.GetChanged())+len(beat.GetAdded()) != 0 {
		t.Fatalf("heartbeat: %v", beat)
	}

	// A new epoch lists everything again and drops edges from the old epoch.
	s.devices[padID].edge(0, true, false)
	again := s.frame(2, t0.Add(time.Second))
	if !again.GetFull() || len(again.GetAdded()) != 2 || len(again.GetChanged()) != 2 || changed(again, radioID).GetAxes()[7] < 0.49 {
		t.Fatalf("new epoch: %v", again)
	}

	if len(changed(again, padID).GetPressed()) != 0 {
		t.Fatal("a full epoch replayed an old edge")
	}
	if repeat := s.frame(2, t0.Add(time.Second+Heartbeat)); repeat != nil && len(repeat.GetChanged()) != 0 {
		t.Fatal("a later frame replayed state or edges")
	}

	// A detached device is removed in the next frame.
	s.detach(radioID)
	gone := s.frame(2, t0.Add(time.Second+Heartbeat+MinInterval))
	if !slices.Equal(gone.GetRemoved(), []uint32{radioID}) || len(gone.GetAdded()) != 0 {
		t.Fatalf("detached: %v", gone)
	}
}

// TestStreamListsRemoved lists a detached device once and clears it on the next
// heartbeat.
func TestStreamListsRemoved(t *testing.T) {
	// Start SDL and open a stream with two virtual devices.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	lib := testSDL(t)
	if !lib.InitSubSystem(sdlInitReader) {
		t.Fatal(lib.GetError())
	}
	defer lib.QuitSubSystem(sdlInitReader)

	// Attach two virtual devices and open them.
	padID, _ := attachVirtual(t, lib, "modlock test pad", true, 6, 15, 0)
	radioID, _ := attachVirtual(t, lib, "modlock test radio", false, 8, 4, 1)
	s := &stream{lib: lib, log: slog.Default(), devices: make(map[uint32]*device)}
	defer s.closeAll()
	s.attach(padID)
	s.attach(radioID)
	pump(lib, s)

	// Detach the radio twice and check that it is removed once.
	t0 := time.Now()
	s.frame(1, t0)
	s.detach(radioID)
	s.detach(radioID)
	gone := s.frame(1, t0.Add(MinInterval))
	if !slices.Equal(gone.GetRemoved(), []uint32{radioID}) || len(gone.GetAdded()) != 0 {
		t.Fatalf("detached: %v", gone)
	}
	if beat := s.frame(1, t0.Add(MinInterval+Heartbeat)); len(beat.GetRemoved()) != 0 {
		t.Fatalf("the device was removed again: %v", beat)
	}
}

// TestStepGivesCommands passes on a command with each frame, and between frames
// once an input moves, and stops at a frame that is not sent.
func TestStepGivesCommands(t *testing.T) {
	// Start SDL and bind the radio's last axis.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	lib := testSDL(t)
	if !lib.InitSubSystem(sdlInitReader) {
		t.Fatal(lib.GetError())
	}
	defer lib.QuitSubSystem(sdlInitReader)

	// Attach two virtual devices and open them.
	padID, _ := attachVirtual(t, lib, "modlock test pad", true, 6, 15, 0)
	radioID, radioJS := attachVirtual(t, lib, "modlock test radio", false, 8, 4, 1)
	s := &stream{lib: lib, log: slog.Default(), devices: make(map[uint32]*device)}
	defer s.closeAll()
	s.attach(padID)
	s.attach(radioID)
	pump(lib, s)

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
	lib.SetJoystickVirtualAxis(radioJS, 7, 32767)
	pump(lib, s)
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
	if !lib.InitSubSystem(sdlInitJoystick | sdlInitGamepad) {
		t.Fatal(lib.GetError())
	}
	t.Cleanup(func() { lib.QuitSubSystem(sdlInitJoystick | sdlInitGamepad) })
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
	id, _ := attachVirtual(t, lib, "modlock hotplug pad", true, 6, 15, 0)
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

// TestMissingSDLSymbol checks both an early and a late missing function without
// invoking any of the partially registered native functions.
func TestMissingSDLSymbol(t *testing.T) {
	for _, missing := range []string{"SDL_SetHint", "SDL_UpdateJoysticks"} {
		t.Run(missing, func(t *testing.T) {
			lib := &sdlLib{}
			err := lib.register(func(name string) (uintptr, error) {
				if name == missing {
					return 0, errors.New("missing " + name)
				}
				return 1, nil
			})
			if err == nil || !strings.Contains(err.Error(), missing) {
				t.Fatalf("register = %v; want missing %s", err, missing)
			}
		})
	}
}

// TestServerStopWaitsForCompletion checks cancellation and drain ordering.
// The buffered channel supplies a reader completion without loading SDL.
func TestServerStopWaitsForCompletion(t *testing.T) {
	// A stopped reader must retain its slot until its completion is drained.
	cancelled := make(chan struct{})
	s := &server{log: slog.Default(), done: make(chan error, 1), cancel: func() { close(cancelled) }}
	stopped := make(chan error, 1)
	go func() { stopped <- s.stop() }()
	<-cancelled
	select {
	case <-stopped:
		t.Fatal("stop returned before reader completion")
	default:
	}

	// Completion releases the slot and preserves the reader's error once.
	failure := errors.New("send failed")
	s.done <- failure
	select {
	case err := <-stopped:
		if !errors.Is(err, failure) {
			t.Fatalf("stop = %v, want %v", err, failure)
		}
	case <-time.After(time.Second):
		t.Fatal("stop did not consume reader completion")
	}
	if s.cancel != nil {
		t.Fatal("stop kept cancellation ownership")
	}
	if err := s.stop(); err != nil {
		t.Fatalf("second stop = %v", err)
	}
}

// TestServerAnswersUnavailable checks that each want epoch is answered before
// SDL loads: opening at once, then unavailable with the load error, and that
// a new epoch tries the load again while a zero epoch answers nothing.
func TestServerAnswersUnavailable(t *testing.T) {
	// A server whose SDL load always fails hands its frames to the test.
	frames := make(chan *pb.ControllerFrame, 8)
	opens := 0
	s := &server{
		ctx:    context.Background(),
		log:    slog.Default(),
		answer: answer{send: func(f *pb.ControllerFrame) error { frames <- f; return nil }},
		open: func(*slog.Logger) (*Reader, error) {
			opens++
			return nil, ErrUnavailable
		},
		done: make(chan error, 1),
	}

	// next takes the next frame, which must be a full answer for epoch, and
	// finish consumes the failed reader's completion as serve would.
	next := func(epoch uint32, reader pb.ControllerReader) {
		t.Helper()
		select {
		case f := <-frames:
			if f.GetEpoch() != epoch || f.GetReader() != reader || !f.GetFull() || len(f.GetAdded())+len(f.GetChanged()) != 0 {
				t.Fatalf("frame = %v; want full epoch %d %v", f, epoch, reader)
			}
			if reader == pb.ControllerReader_CONTROLLER_READER_UNAVAILABLE && f.GetReason() != ErrUnavailable.Error() {
				t.Fatalf("reason = %q; want %q", f.GetReason(), ErrUnavailable.Error())
			}
		case <-time.After(time.Second):
			t.Fatalf("no frame for epoch %d %v", epoch, reader)
		}
	}
	finish := func() {
		t.Helper()
		if err := <-s.done; err != nil {
			t.Fatal(err)
		}
		s.cancel = nil
	}

	// The first want opens, and the failed load answers why.
	if err := s.want(&pb.ControllerWant{Epoch: 1}); err != nil {
		t.Fatal(err)
	}
	next(1, pb.ControllerReader_CONTROLLER_READER_OPENING)
	next(1, pb.ControllerReader_CONTROLLER_READER_UNAVAILABLE)
	finish()

	// A new epoch tries the load again.
	if err := s.want(&pb.ControllerWant{Epoch: 2}); err != nil {
		t.Fatal(err)
	}
	next(2, pb.ControllerReader_CONTROLLER_READER_OPENING)
	next(2, pb.ControllerReader_CONTROLLER_READER_UNAVAILABLE)
	finish()
	if opens != 2 {
		t.Fatalf("opens = %d; want 2", opens)
	}

	// A want that arrives before serve collects the failed reader opens
	// again too.
	if err := s.want(&pb.ControllerWant{Epoch: 3}); err != nil {
		t.Fatal(err)
	}
	next(3, pb.ControllerReader_CONTROLLER_READER_OPENING)
	next(3, pb.ControllerReader_CONTROLLER_READER_UNAVAILABLE)
	if err := s.want(&pb.ControllerWant{Epoch: 4}); err != nil {
		t.Fatal(err)
	}
	next(4, pb.ControllerReader_CONTROLLER_READER_OPENING)
	next(4, pb.ControllerReader_CONTROLLER_READER_UNAVAILABLE)
	finish()
	if opens != 4 {
		t.Fatalf("opens = %d; want 4", opens)
	}

	// No want answers nothing, and the stopped reader's state stays unsent.
	if err := s.want(&pb.ControllerWant{Epoch: 0}); err != nil {
		t.Fatal(err)
	}
	select {
	case f := <-frames:
		t.Fatalf("frame %v after want 0", f)
	default:
	}
}
