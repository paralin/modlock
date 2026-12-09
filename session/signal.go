package session

// signal is a broadcast channel replaced on each notify, so readers watching
// the previous channel wake once and observe the next state.
type signal chan struct{}

// newSignal returns an open broadcast signal channel.
func newSignal() signal {
	return make(signal)
}

// notify closes the current signal and replaces it with a fresh open one.
// Callers must hold the mutex that guards the signal field.
func (s *signal) notify() {
	close(*s)
	*s = make(signal)
}
