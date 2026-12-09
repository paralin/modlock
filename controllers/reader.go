// Package controllers reads the game controllers on a player's PC through
// SDL3 and yields the ControllerFrames a client streams to the game's host,
// as modlock.wasm.controllers describes.
//
// SDL3 is loaded at run time, so a client without it runs on and reports
// the reader unavailable, with the load error, to the host. SDL opens a
// device without exclusive access, so Steam Input and the game keep reading
// it, and the reader asks for no enhanced reports or lights that would change
// what other programs see.
package controllers

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"runtime"
	"slices"
	"sync/atomic"
	"time"

	pb "github.com/paralin/modlock/src/wasm/controllers"
)

// Heartbeat is the longest a running reader goes without sending a frame,
// well inside the host's 200 millisecond stale deadline.
const Heartbeat = 50 * time.Millisecond

// MinInterval is the shortest gap between two frames: 128 a second, two per
// 64 Hz server tick. Presses and releases in between wait for the next one.
const MinInterval = time.Second / 128

// virtualWait is the longest wait, in milliseconds, while virtual devices
// run, so their inputs move at the frame rate.
const virtualWait = int32(MinInterval / time.Millisecond)

// loaded caches SDL3 after the first successful load.
var loaded sdlCache

// load returns SDL3, retrying a previous failed load.
func load() (*sdlLib, error) {
	return loaded.load()
}

// Reader streams the controllers attached to this PC. SDL's state is
// process-wide, so one Run goes at a time.
type Reader struct {
	// lib is the loaded SDL3.
	lib *sdlLib
	// log receives device diagnostics.
	log *slog.Logger
	// epoch is the want epoch the next frame answers, 0 before any want.
	epoch atomic.Uint32
	// binding is the want's command binding, nil while it has none.
	binding atomic.Pointer[pb.CommandBinding]
}

// LoadSDL loads the SDL3 library at path for every later Open, for an
// application that ships its own copy somewhere the reader does not look,
// such as a directory it unpacks into. It does nothing once a load has
// succeeded.
func LoadSDL(path string) error {
	return loaded.loadPath(path)
}

// Open loads SDL3, or returns ErrUnavailable when it cannot be loaded; a
// later Open tries again. A nil log uses slog's default.
func Open(log *slog.Logger) (*Reader, error) {
	lib, err := load()
	if err != nil {
		return nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	return &Reader{lib: lib, log: log}, nil
}

// Want sets the want epoch the frames answer and the command binding the
// commands apply, nil for none. A running reader sends a full frame for each
// new epoch.
func (r *Reader) Want(epoch uint32, binding *pb.CommandBinding) {
	if len(binding.GetAxes())+len(binding.GetButtons()) == 0 && binding.GetMarker() == 0 {
		binding = nil
	}
	r.epoch.Store(epoch)
	r.binding.Store(binding)
	r.lib.wake()
}

// Run opens every attached device, follows hotplug and focus, and calls send
// with each frame until ctx ends, then closes the devices and returns nil.
// With each frame it applies the want's command binding and passes the
// result to commands, when commands is not nil, and nil once it stops. It
// sends nothing until Want gives an epoch. A send error ends Run with it.
func (r *Reader) Run(ctx context.Context, send func(*pb.ControllerFrame) error, commands CommandSink) error {
	return r.run(ctx, send, commands, func() {})
}

// run is Run, calling ready once SDL has started and the devices are open,
// before the first frame. An error before ready means SDL could not start.
func (r *Reader) run(ctx context.Context, send func(*pb.ControllerFrame) error, commands CommandSink, ready func()) error {
	// SDL reads devices on the thread that started it.
	lib := r.lib
	lib.running.Lock()
	defer lib.running.Unlock()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Start SDL's joystick and gamepad layers, and wake them when ctx ends.
	if !lib.InitSubSystem(sdlInitReader) {
		return errors.New("controllers: start SDL: " + lib.GetError())
	}
	defer lib.QuitSubSystem(sdlInitReader)
	defer context.AfterFunc(ctx, lib.wake)()

	// Open the devices attached now; later ones arrive as events.
	s := &stream{lib: lib, log: r.log, devices: make(map[uint32]*device)}
	defer s.closeAll()
	if commands != nil {
		defer commands(nil)
	}
	for _, id := range lib.joysticks() {
		s.attach(id)
	}

	// Attach the virtual devices VirtualEnv asks for; they arrive as events.
	var virtual *virtualDevices
	if wantVirtual() {
		var err error
		if virtual, err = openVirtual(lib); err != nil {
			return err
		}
		defer virtual.detach()
	}

	// Send each frame that is due, then wait for an event or the next one.
	ready()
	var ev sdlEvent
	for ctx.Err() == nil {
		// Move the virtual inputs, and apply them before the frame reads.
		if virtual != nil {
			virtual.set(time.Now())
			lib.UpdateJoysticks()
			lib.drain(&ev, s.event)
		}

		// Answer the want, then sleep until an event or the next frame.
		if err := s.step(r.epoch.Load(), r.binding.Load(), send, commands); err != nil {
			return err
		}
		wait := s.wait(time.Now())
		if virtual != nil {
			wait = min(wait, virtualWait)
		}
		if lib.WaitEventTimeout(&ev, wait) {
			s.event(&ev)
			lib.drain(&ev, s.event)
		}
	}
	return nil
}

// stream holds the open devices and what the host has received of them.
type stream struct {
	// lib is the running SDL3.
	lib *sdlLib
	// log receives device diagnostics.
	log *slog.Logger
	// focus tracks whether the game has the foreground.
	focus focusWatch
	// devices maps each open joystick id to its device.
	devices map[uint32]*device
	// removed lists the ids of announced devices detached since the last
	// frame.
	removed []uint32

	// epoch is the epoch the last frame carried.
	epoch uint32
	// focused is the focus the last frame carried.
	focused bool
	// last is when the last frame went.
	last time.Time
	// dirty is whether an input changed since the last frame.
	dirty bool
	// cmdDirty is whether an input changed since the last command.
	cmdDirty bool
	// cmdBinding is the binding the last command applied.
	cmdBinding *pb.CommandBinding

	// binder applies the current command binding, and keeps its threshold
	// latches until the binding or its device changes.
	binder *binder
	// bound is the device binder reads, 0 for none.
	bound uint32
}

// changed records that an input or device changed, for the next frame and
// command.
func (s *stream) changed() {
	s.dirty, s.cmdDirty = true, true
}

// attach opens joystick id unless it is open. A device that fails to open,
// such as one another program holds exclusively, is logged and left out.
func (s *stream) attach(id uint32) {
	// Skip an open device.
	if s.devices[id] != nil {
		return
	}

	// Open it, or log why it cannot be read.
	d, err := openDevice(s.lib, id)
	if err != nil {
		s.log.Warn("controller unavailable", "id", id, "err", err)
		return
	}
	s.devices[id] = d
	s.changed()
}

// detach closes joystick id and tells the host if it knew the device.
func (s *stream) detach(id uint32) {
	// Skip a device that is not open.
	d := s.devices[id]
	if d == nil {
		return
	}

	// Close it, and list it as removed if a frame announced it.
	if d.close(s.lib) {
		s.removed = append(s.removed, id)
	}
	delete(s.devices, id)
	s.changed()
}

// closeAll closes every device.
func (s *stream) closeAll() {
	for _, d := range s.devices {
		d.close(s.lib)
	}
	clear(s.devices)
}

// event applies one SDL event: hotplug, a button edge, or any input change.
func (s *stream) event(ev *sdlEvent) {
	switch kind := ev.kind(); kind {
	case sdlEventJoystickAdded:
		s.attach(ev.which())
	case sdlEventJoystickRemoved:
		s.detach(ev.which())
	case sdlEventJoystickButtonDown, sdlEventJoystickButtonUp, sdlEventGamepadButtonDown, sdlEventGamepadButtonUp:
		if d := s.devices[ev.which()]; d != nil && s.focused {
			pad := kind == sdlEventGamepadButtonDown || kind == sdlEventGamepadButtonUp
			down := kind == sdlEventJoystickButtonDown || kind == sdlEventGamepadButtonDown
			d.edge(ev.button(), down, pad)
		}
		s.changed()
	default:
		if kind >= sdlEventInputFirst && kind < sdlEventInputEnd {
			s.changed()
		}
	}
}

// wait returns how many milliseconds to wait for an event before the next
// frame is due: MinInterval after the last one once an input changed, and
// Heartbeat otherwise.
func (s *stream) wait(now time.Time) int32 {
	due := s.last.Add(Heartbeat)
	if s.dirty {
		due = s.last.Add(MinInterval)
	}
	return int32(max(due.Sub(now)+time.Millisecond-1, 0) / time.Millisecond)
}

// step sends the frame due now for epoch, then passes commands the
// binding's command when a frame went, an input changed, or the binding did.
func (s *stream) step(epoch uint32, binding *pb.CommandBinding, send func(*pb.ControllerFrame) error, commands CommandSink) error {
	// Send the frame that is due.
	now := time.Now()
	frame := s.frame(epoch, now)
	if frame != nil {
		if err := send(frame); err != nil {
			return err
		}
	}

	// Between frames, read live so sticks move without waiting a frame.
	if commands == nil || epoch == 0 || (frame == nil && !s.cmdDirty && binding == s.cmdBinding) {
		return nil
	}
	s.cmdDirty, s.cmdBinding = false, binding
	if frame == nil {
		commands(s.commandLive(binding, now))
	} else {
		commands(s.command(binding, now))
	}
	return nil
}

// frame returns the frame due at now for epoch, or nil when none is: the
// whole set for a new epoch, and otherwise what changed, at most every
// MinInterval, or an empty heartbeat after Heartbeat.
func (s *stream) frame(epoch uint32, now time.Time) *pb.ControllerFrame {
	// Decide whether a frame is due.
	if epoch == 0 {
		return nil
	}
	full := epoch != s.epoch
	focused := s.focus.Focused()
	since := now.Sub(s.last)
	if !full && (since < MinInterval || (!s.dirty && focused == s.focused && since < Heartbeat)) {
		return nil
	}

	// A full frame lists every device; a change frame the removed ones.
	frame := &pb.ControllerFrame{Epoch: epoch, Full: full, Focused: focused}
	if !full {
		frame.Removed = s.removed
	}
	s.removed = nil

	// List each new device, and each state that changed or has edges.
	for _, id := range slices.Sorted(maps.Keys(s.devices)) {
		s.devices[id].appendFrame(s.lib, frame)
	}
	s.epoch, s.focused, s.last, s.dirty = epoch, focused, now, false
	return frame
}

// command applies binding to the states the last frame read, or returns nil
// when there is none, no device matches it, or the game is unfocused.
func (s *stream) command(binding *pb.CommandBinding, at time.Time) *Command {
	return s.applyCommand(binding, at, false)
}

// commandLive applies binding to a live SDL read between network frames so the
// local command sink receives stick updates without waiting for MinInterval.
func (s *stream) commandLive(binding *pb.CommandBinding, at time.Time) *Command {
	return s.applyCommand(binding, at, true)
}

// applyCommand applies binding to its device's state, or returns nil when
// there is no binding, no device matches it, or the game is unfocused. It
// reads the state and focus the last frame carried, or live ones when live.
// It keeps reading the device it picked while that one stays attached, so a
// second device plugged in does not take over, and a new binding or device
// starts with every threshold released.
func (s *stream) applyCommand(binding *pb.CommandBinding, at time.Time, live bool) *Command {
	// Drop the binder with the binding.
	if binding == nil {
		s.binder, s.bound = nil, 0
		return nil
	}

	// Keep the device picked before, or pick the lowest id that matches.
	d := s.devices[s.bound]
	if s.binder == nil || s.binder.binding != binding || d == nil {
		s.binder, s.bound, d = newBinder(binding), 0, nil
		for _, id := range slices.Sorted(maps.Keys(s.devices)) {
			if s.binder.picks(s.devices[id].info) {
				s.bound, d = id, s.devices[id]
				break
			}
		}
	}
	if d == nil {
		return nil
	}

	// Apply the binding to a focused state.
	focused, st := s.focused, d.sent
	if live {
		focused, st = s.focus.Focused(), nil
	}
	if !focused {
		return nil
	}
	if st == nil {
		st = d.read(s.lib, true)
	}
	return s.binder.command(st, at)
}
