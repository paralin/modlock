package controllers

import (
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

// failingServer is a server whose SDL load always fails, and the frames it
// answers with.
type failingServer struct {
	*server
	// frames holds the frames sent.
	frames chan *pb.ControllerFrame
	// opens counts the loads tried.
	opens int
}

// newFailingServer returns a failing server that serves no wants yet.
func newFailingServer(t *testing.T) *failingServer {
	s := &failingServer{frames: make(chan *pb.ControllerFrame, 8)}
	s.server = &server{
		ctx:    t.Context(),
		log:    slog.Default(),
		answer: answer{send: func(f *pb.ControllerFrame) error { s.frames <- f; return nil }},
		open: func(*slog.Logger) (*Reader, error) {
			s.opens++
			return nil, ErrUnavailable
		},
		done: make(chan error, 1),
	}
	return s
}

// ask gives the server a want for epoch.
func (s *failingServer) ask(t *testing.T, epoch uint32) {
	t.Helper()
	if err := s.want(&pb.ControllerWant{Epoch: epoch}); err != nil {
		t.Fatal(err)
	}
}

// expectAnswers takes the two frames that answer epoch: opening at once, then
// unavailable with the load error, each full and without devices.
func (s *failingServer) expectAnswers(t *testing.T, epoch uint32) {
	t.Helper()
	for _, want := range []*pb.ControllerFrame{
		{Epoch: epoch, Full: true, Reader: pb.ControllerReader_CONTROLLER_READER_OPENING},
		{Epoch: epoch, Full: true, Reader: pb.ControllerReader_CONTROLLER_READER_UNAVAILABLE, Reason: ErrUnavailable.Error()},
	} {
		select {
		case f := <-s.frames:
			if !f.EqualVT(want) {
				t.Fatalf("answered %v, want %v", f, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("no answer, want %v", want)
		}
	}
}

// finish consumes the failed reader's completion as serve would.
func (s *failingServer) finish(t *testing.T) {
	t.Helper()
	if err := <-s.done; err != nil {
		t.Fatal(err)
	}
	s.cancel = nil
}

// TestServerAnswersUnavailable checks that each want epoch is answered before
// SDL loads: opening at once, then unavailable with the load error, and that
// a new epoch tries the load again while a zero epoch answers nothing.
func TestServerAnswersUnavailable(t *testing.T) {
	// Each epoch opens, and the failed load answers why.
	s := newFailingServer(t)
	for epoch := range uint32(2) {
		s.ask(t, epoch+1)
		s.expectAnswers(t, epoch+1)
		s.finish(t)
	}

	// A want that arrives before serve collects the failed reader opens
	// again too.
	s.ask(t, 3)
	s.expectAnswers(t, 3)
	s.ask(t, 4)
	s.expectAnswers(t, 4)
	s.finish(t)
	if s.opens != 4 {
		t.Fatalf("opens = %d; want 4", s.opens)
	}

	// No want answers nothing, and the stopped reader's state stays unsent.
	s.ask(t, 0)
	select {
	case f := <-s.frames:
		t.Fatalf("frame %v after want 0", f)
	default:
	}
}

// TestServeEndsWithItsWants returns once the wants close, and with the error of
// a frame it could not send.
func TestServeEndsWithItsWants(t *testing.T) {
	// Serve wants that close after one.
	s := newFailingServer(t)
	wants := make(chan *pb.ControllerWant, 1)
	wants <- &pb.ControllerWant{Epoch: 1}
	served := make(chan error, 1)
	go func() { served <- s.serve(wants) }()
	s.expectAnswers(t, 1)
	close(wants)
	if err := <-served; err != nil {
		t.Fatalf("serve = %v after the wants closed", err)
	}

	// Fail the first answer.
	broken := errors.New("send failed")
	s = newFailingServer(t)
	s.answer.send = func(*pb.ControllerFrame) error { return broken }
	wants = make(chan *pb.ControllerWant, 1)
	wants <- &pb.ControllerWant{Epoch: 1}
	if err := s.serve(wants); !errors.Is(err, broken) {
		t.Fatalf("serve = %v, want %v", err, broken)
	}
}
