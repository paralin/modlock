package studio

import (
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/errors"
)

// RenderPage is the page's address, relative to the server's root, that
// draws the render job instead of browsing.
const RenderPage = "/?render"

// Render hands a list of shots to the page at RenderPage and passes each
// picture it sends back to save. One page draws the job; a second page that
// opens it draws it again, and the later answer for a shot is saved over the
// first.
type Render struct {
	// job is the list of shots the page draws.
	job *RenderJob
	// save keeps one shot's answer.
	save func(index int, result *ShotResult) error

	// heard gets a value each time the page asks for the job or answers a
	// shot, without blocking.
	heard chan struct{}

	// done closes when every shot has an answer or the page gives up.
	done chan struct{}
	// mu guards the fields below.
	mu sync.Mutex
	// answered marks each shot that has an answer.
	answered []bool
	// left is how many shots have none, or zero once the render ended.
	left int
	// err is the first failure.
	err error
}

// NewRender returns a render of shots that calls save once for each shot's
// first answer, from the server's goroutines one at a time.
func NewRender(shots []*Shot, save func(index int, result *ShotResult) error) *Render {
	r := &Render{
		job:      &RenderJob{Shots: shots},
		save:     save,
		answered: make([]bool, len(shots)),
		left:     len(shots),
		done:     make(chan struct{}),
		heard:    make(chan struct{}, 1),
	}
	if r.left == 0 {
		close(r.done)
	}
	return r
}

// Wait returns when every shot has an answer, with the first error save
// returned. It gives up when ctx ends, when the page reports that it cannot
// draw, when the page has not asked for the job within start, and when it then
// sends no answer for longer than stall. A zero limit waits forever.
func (r *Render) Wait(ctx context.Context, start, stall time.Duration) error {
	// Arm the limit for the page to ask for the job.
	limit := start
	//gostyle:timer deadline
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for asked := false; ; asked = true {
		// Wait for the page's next sign of life.
		var expired <-chan time.Time
		if limit != 0 {
			timer.Reset(limit)
			expired = timer.C
		}
		select {
		case <-r.done:
			r.mu.Lock()
			defer r.mu.Unlock()
			return r.err
		case <-ctx.Done():
			return ctx.Err()
		case <-r.heard:
			limit = stall
		case <-expired:
			if !asked {
				return errors.Errorf("the page did not ask for its shots within %s; it may be from another build of Studio, or its script failed", limit)
			}
			return errors.Errorf("the page stopped answering for %s", limit)
		}
	}
}

// hear notes a sign of life from the page.
func (r *Render) hear() {
	select {
	case r.heard <- struct{}{}:
	default:
	}
}

// routes adds the render routes to mux.
func (r *Render) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/render/job", answer(func(w http.ResponseWriter, _ *http.Request) error {
		r.hear()
		return writeMessage(w, r.job)
	}))
	mux.HandleFunc("POST /api/render/failed", answer(r.failed))
	mux.HandleFunc("POST /api/render/shot/{index}", answer(r.shot))
}

// maxReasonBytes caps the reason the page gives for failing.
const maxReasonBytes = 4 << 10

// failed ends the render with the page's reason it cannot draw any more.
func (r *Render) failed(w http.ResponseWriter, req *http.Request) error {
	// Read the reason.
	reason, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxReasonBytes))
	if err != nil {
		return fail(http.StatusBadRequest, err)
	}

	// End the render, unless it already ended.
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.left == 0 {
		return nil
	}
	if r.err == nil {
		r.err = errors.New("the page failed: " + strings.TrimSpace(string(reason)))
	}
	r.left = 0
	close(r.done)
	return nil
}

// maxShotBytes caps one rendered shot payload accepted by POST /api/render/shot/{index}.
const maxShotBytes = 64 << 20

// shot saves one shot's answer.
func (r *Render) shot(w http.ResponseWriter, req *http.Request) error {
	// Read which shot and its answer.
	index, err := strconv.Atoi(req.PathValue("index"))
	if err != nil || index < 0 || index >= len(r.answered) {
		return fail(http.StatusNotFound, errors.New("no such shot"))
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, req.Body, maxShotBytes))
	result := &ShotResult{}
	if err == nil {
		err = result.UnmarshalVT(body)
	}
	if err != nil {
		return fail(http.StatusBadRequest, err)
	}

	// Save it, keeping the first error for Wait.
	r.hear()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.left == 0 {
		return nil
	}
	err = r.save(index, result)
	if err != nil && r.err == nil {
		r.err = errors.Wrapf(err, "shot %d", index)
	}

	// Finish when it was the last to be answered.
	if !r.answered[index] {
		r.answered[index] = true
		if r.left--; r.left == 0 {
			close(r.done)
		}
	}
	return err
}
