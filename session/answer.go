package session

import (
	"cmp"
	"context"

	"github.com/paralin/modlock/src/host_app/control"
)

// maxAnswers bounds the forwarded calls answered at once; later ones wait.
const maxAnswers = 8

// answer ends one forwarded call with what fn answers, or with why it could
// not, waiting for a turn among the answers in progress.
func answer(ctx context.Context, link *Control, fn func(context.Context, *control.ServiceCall) ([]byte, error), turns chan struct{}, call *control.ServiceCall) {
	// Take a turn, then ask.
	ended := &control.ServiceAnswer{Id: call.GetId()}
	select {
	case turns <- struct{}{}:
		defer func() { <-turns }()
		if fn == nil {
			ended.Error = "this session forwards no services"
		} else if payload, err := fn(ctx, call); err != nil {
			ended.Error = cmp.Or(err.Error(), "the service failed")
		} else {
			ended.Payload = payload
		}
	case <-ctx.Done():
		ended.Error = "the session ended"
	}

	// Send the answer; a session that ended sends nothing.
	_ = link.Answer(ctx, ended)
}
