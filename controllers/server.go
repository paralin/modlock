package controllers

import (
	"context"
	"log/slog"
	"sync"

	pb "github.com/paralin/modlock/src/wasm/controllers"
)

// Serve reads this PC's controllers while the latest want epoch is nonzero,
// passing each frame to send, until ctx ends, wants closes or send fails. A
// zero epoch closes the devices, so a player whose controllers no mod watches
// has none open. It answers each epoch at once: opening while SDL loads and
// starts, the devices once it reads, and unavailable with the error where SDL
// cannot start, which it tries again on the next epoch. While the want
// carries a command binding, it passes the binding's commands to commands,
// when commands is not nil.
func Serve(ctx context.Context, log *slog.Logger, wants <-chan *pb.ControllerWant, send func(*pb.ControllerFrame) error, commands CommandSink) error {
	if log == nil {
		log = slog.Default()
	}
	s := &server{ctx: ctx, log: log, answer: answer{send: send}, commands: commands, open: Open, done: make(chan error, 1)}
	return s.serve(wants)
}

// server runs one reader for Serve while a want holds, and answers each want
// epoch at once, as Controllers.tla's client does.
type server struct {
	// ctx bounds the server and every reader it runs.
	ctx context.Context
	// log receives reader diagnostics.
	log *slog.Logger
	// answer answers each want epoch.
	answer answer
	// commands receives the reader's commands, or is nil.
	commands CommandSink
	// open loads SDL3 for each reader start: Open, or a stand-in in tests.
	open func(*slog.Logger) (*Reader, error)

	// cancel stops the running reader; nil while none runs.
	cancel context.CancelFunc
	// done receives the running reader's result.
	done chan error
}

// answer answers each want epoch with the reader's state. Until the reader
// reads, it sends a full frame naming the state, opening or unavailable; once
// the reader reads, the reader answers with its devices. One of them sends at
// a time: the reader sends only after read hands it the epochs, and answer
// sends only before that, under mu.
type answer struct {
	// send delivers each frame.
	send func(*pb.ControllerFrame) error

	// mu guards the fields below.
	mu sync.Mutex
	// epoch is the latest want epoch, 0 while none.
	epoch uint32
	// binding is the latest want's command binding.
	binding *pb.CommandBinding
	// reader answers the epochs once it reads, and is nil before.
	reader *Reader
	// state is the reader's state while reader is nil.
	state pb.ControllerReader
	// reason explains an unavailable state.
	reason string
}

// want records the want's epoch and binding and answers it: through the
// reader once it reads, and with the opening state while it starts. It
// returns false, sending nothing, once the reader has failed, so the caller
// opens a new one for the want.
func (a *answer) want(want *pb.ControllerWant) (bool, error) {
	// Record the want, then answer it through the reader or the current state.
	a.mu.Lock()
	defer a.mu.Unlock()
	a.epoch, a.binding = want.GetEpoch(), want.GetBinding()
	if a.reader != nil {
		a.reader.Want(a.epoch, a.binding)
		return true, nil
	}
	if a.state == pb.ControllerReader_CONTROLLER_READER_UNAVAILABLE {
		return false, nil
	}
	return true, a.tell()
}

// open records a reader starting for want, and tells its epoch it is
// opening.
func (a *answer) open(want *pb.ControllerWant) error {
	// Forget the old reader and tell the want's epoch it is opening.
	a.mu.Lock()
	defer a.mu.Unlock()
	a.epoch, a.binding, a.reader = want.GetEpoch(), want.GetBinding(), nil
	a.state, a.reason = pb.ControllerReader_CONTROLLER_READER_OPENING, ""
	return a.tell()
}

// fail records a reader that could not start, and tells the current epoch
// why.
func (a *answer) fail(reason string) error {
	// Drop the reader and tell the current epoch why it is unavailable.
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reader = nil
	a.state, a.reason = pb.ControllerReader_CONTROLLER_READER_UNAVAILABLE, reason
	return a.tell()
}

// idle forgets the epoch and the stopped reader, as no want holds.
func (a *answer) idle() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.epoch, a.binding, a.reader = 0, nil, nil
}

// read hands the epochs to reader, which sends its full set for the current
// one.
func (a *answer) read(reader *Reader) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reader = reader
	reader.Want(a.epoch, a.binding)
}

// tell sends the reader's state for the current epoch, if any. Callers hold
// mu.
func (a *answer) tell() error {
	if a.epoch == 0 {
		return nil
	}
	return a.send(&pb.ControllerFrame{Epoch: a.epoch, Full: true, Reader: a.state, Reason: a.reason})
}

// want starts the reader for a nonzero epoch, or stops it for zero, and
// returns a send error from a reader it stopped.
func (s *server) want(want *pb.ControllerWant) error {
	// Stop reading while nothing is wanted.
	if want.GetEpoch() == 0 {
		err := s.stop()
		s.answer.idle()
		return err
	}

	// Answer the epoch through the running reader, or collect one that failed,
	// whose completion may not have reached serve yet.
	if s.cancel != nil {
		answered, err := s.answer.want(want)
		if answered || err != nil {
			return err
		}
		if err := s.stop(); err != nil {
			return err
		}
	}

	// Otherwise start one, so an idle or failed reader opens again.
	if err := s.answer.open(want); err != nil {
		return err
	}
	run, cancel := context.WithCancel(s.ctx)
	s.cancel = cancel
	go func() { s.done <- s.run(run) }()
	return nil
}

// run loads and starts SDL and reads the devices until ctx ends. A reader
// that cannot start reports itself unavailable and returns nil, so the next
// want tries again; a send error ends it with that error.
func (s *server) run(ctx context.Context) error {
	// Load SDL3.
	reader, err := s.open(s.log)
	if err != nil {
		return s.unavailable(err)
	}

	// Start it and read, handing the epochs to the reader once it reads.
	s.log.Info("controllers: reading devices")
	started := false
	err = reader.run(ctx, s.answer.send, s.commands, func() {
		started = true
		s.answer.read(reader)
	})
	if err != nil && !started {
		return s.unavailable(err)
	}
	return err
}

// unavailable reports a reader that could not start, logging err.
func (s *server) unavailable(err error) error {
	s.log.Info("controllers unavailable", "err", err)
	return s.answer.fail(err.Error())
}

// stop ends a running reader, closing its devices, and returns its error.
func (s *server) stop() error {
	// Skip a reader that is not running.
	if s.cancel == nil {
		return nil
	}

	// Cancel it and wait for its devices to close.
	s.cancel()
	s.cancel = nil
	err := <-s.done
	s.log.Info("controllers: closed devices")
	return err
}

// serve follows demand and consumes the completion of the reader it starts.
func (s *server) serve(wants <-chan *pb.ControllerWant) error {
	defer s.stop()
	for {
		select {
		case <-s.ctx.Done():
			return nil
		case err := <-s.done:
			s.cancel = nil
			if err != nil {
				return err
			}
		case want, ok := <-wants:
			if !ok {
				return nil
			}
			if err := s.want(want); err != nil {
				return err
			}
		}
	}
}
