package controllers

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	pb "github.com/paralin/modlock/src/wasm/controllers"
)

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
