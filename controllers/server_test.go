package controllers

import (
	"errors"
	"log/slog"
	"testing"
	"time"

	pb "github.com/paralin/modlock/src/wasm/controllers"
)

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
