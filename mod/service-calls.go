package mod

import "time"

// pending holds the callback of each request the host accepted, by the number
// the host gave it, until the request ends.
type pending[F any] struct {
	// waiting maps a request's number to its callback.
	waiting map[uint64]F
}

// add keeps the callback of a request the host accepted.
func (p *pending[F]) add(request uint64, done F) {
	if p.waiting == nil {
		p.waiting = map[uint64]F{}
	}
	p.waiting[request] = done
}

// claim takes a request's callback, and is false for a request that already
// ended. The callback leaves the map before it runs, so one that delivers the
// same end again finds nothing, and each request ends once.
func (p *pending[F]) claim(request uint64) (F, bool) {
	done, ok := p.waiting[request]
	delete(p.waiting, request)
	return done, ok
}

// serviceCalls owns pending host-service completions, separate from inbound services.
type serviceCalls struct {
	pending[func(reply []byte, err error)]
}

// calls holds the default module's pending service calls.
var calls serviceCalls

// start registers a successful start or defers a refused start until the next frame.
func (c *serviceCalls) start(service, method string, payload []byte, timeout time.Duration, done func([]byte, error)) {
	// A call the host refuses to start ends in the next frame as well, so
	// done never runs before this returns.
	call, err := StartServiceCall(service, method, payload, uint32(timeout.Milliseconds()))
	if err != nil {
		After(0, func() { done(nil, &ServiceError{Failure: ServiceFailureUnavailable, Message: err.Error()}) })
		return
	}
	c.add(call, done)
}

// ServiceReplied ends one started service call.
func (c *serviceCalls) ServiceReplied(event *ServiceRepliedEvent) error {
	// Skip a call that already ended.
	done, ok := c.claim(event.GetCall())
	if !ok {
		return nil
	}

	// Run the callback with the reply, or with why there is none.
	if event.GetFailure() != ServiceFailureNone {
		done(nil, &ServiceError{Failure: event.GetFailure(), Message: event.GetError()})
		return nil
	}
	done(event.GetPayload(), nil)
	return nil
}
