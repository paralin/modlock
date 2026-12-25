package publish

import (
	"context"
	"encoding/binary"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/paralin/modlock/internal/filelock"
	"github.com/pkg/errors"
)

const (
	// maxBatch is the most events one batch holds.
	maxBatch = 500
	// batchLimit is the longest a batch waits for more events.
	batchLimit = 2 * time.Second
	// maxBackoff is the longest wait before the watch connects again.
	maxBackoff = 30 * time.Second
)

// ErrWatched reports that another process already watches the mod.
var ErrWatched = errors.New("another modlock watch is already waiting for this mod's events")

// PlaytestWatch waits for the events of a linked mod's playtests. It saves
// each batch before it prints it and acknowledges the batch only when it next
// waits, so a batch whose printing was cut short is printed again.
type PlaytestWatch struct {
	// linked calls the service with the mod's link.
	linked *Linked
	// inboxPath is the file with the reader's place and its last batch.
	inboxPath string
	// print prints one batch. An error leaves the batch to print again.
	print func([]*PlaytestEvent) error
	// lost hears why a connection dropped before the watch connects again.
	lost func(error)
	// settle is how long the stream stays quiet before a batch is whole.
	settle time.Duration
	// idle is how long the stream may send nothing, not even a keepalive,
	// before the watch takes it as dropped.
	idle time.Duration
	// backoff is the wait after a first dropped connection. It doubles with
	// each failure up to maxBackoff.
	backoff time.Duration
}

// NewPlaytestWatch returns a watch on the mod of link, whose place it keeps in
// links. print prints each batch, and lost hears why a connection dropped.
func NewPlaytestWatch(links *Links, link *Link, print func([]*PlaytestEvent) error, lost func(error)) *PlaytestWatch {
	return &PlaytestWatch{
		linked:    &Linked{Link: link},
		inboxPath: links.path(link.GetSlug(), inboxSuffix),
		print:     print,
		lost:      lost,
		settle:    250 * time.Millisecond,
		idle:      time.Minute,
		backoff:   time.Second,
	}
}

// Run acknowledges the batch the previous run printed, waits for the next
// one, prints it and returns. With follow it keeps printing batches until ctx
// ends. It returns ErrLinkEnded once the link has ended, and ErrWatched while
// another process watches the mod.
func (w *PlaytestWatch) Run(ctx context.Context, follow bool) error {
	// Take the reader's place.
	inbox, held, err := w.open()
	if err != nil {
		return err
	}
	defer held.Close()

	// Print again a batch whose printing never finished.
	if len(inbox.GetBatch()) != 0 && !inbox.GetPrinted() {
		if err := w.deliver(inbox); err != nil || !follow {
			return err
		}
	}
	if err := w.acknowledge(inbox); err != nil {
		return err
	}

	// Read the stream until this run returns.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events := make(chan *PlaytestEvent, maxBatch)
	var ended error
	go func() {
		defer close(events)
		ended = w.read(ctx, inbox.GetPosition(), events)
	}()

	// Print each batch. The reader sets ended before it closes events.
	for {
		inbox.Batch = w.collect(events)
		if len(inbox.GetBatch()) == 0 {
			return ended
		}
		if carriesNews(inbox.GetBatch()) {
			if err := w.deliver(inbox); err != nil || !follow {
				return err
			}
		}
		if err := w.acknowledge(inbox); err != nil {
			return err
		}
	}
}

// carriesNews reports whether batch holds an event to print, rather than only
// new positions.
func carriesNews(batch []*PlaytestEvent) bool {
	return slices.ContainsFunc(batch, func(event *PlaytestEvent) bool { return event.GetBody() != nil })
}

// Again prints the saved batch again and leaves it as it was, so the next Run
// treats it as if Again had not run. It reports whether there was a batch, and
// returns ErrWatched while another process watches the mod.
func (w *PlaytestWatch) Again() (bool, error) {
	// Read the batch, which stays saved until the next Run.
	inbox, held, err := w.open()
	if err != nil {
		return false, err
	}
	defer held.Close()
	if len(inbox.GetBatch()) == 0 {
		return false, nil
	}

	// Print it.
	return true, errors.Wrap(w.print(inbox.GetBatch()), "print the events")
}

// open reads the inbox and locks it, so one process at a time moves the
// reader's place. Closing the returned file releases the lock.
func (w *PlaytestWatch) open() (*PlaytestInbox, io.Closer, error) {
	// Lock the inbox.
	held, err := filelock.Lock(w.inboxPath+".lock", true, false)
	if errors.Is(err, filelock.ErrLocked) {
		return nil, nil, errors.Wrap(ErrWatched, w.linked.Link.GetSlug())
	}
	if err != nil {
		return nil, nil, errors.Wrap(err, "lock the mod's events")
	}

	// Read it.
	inbox := &PlaytestInbox{}
	if _, err := readPrivate(w.inboxPath, inbox); err != nil {
		_ = held.Close()
		return nil, nil, errors.Wrap(err, "read the mod's saved events")
	}
	return inbox, held, nil
}

// deliver saves inbox's batch, prints it, and records that it was printed.
func (w *PlaytestWatch) deliver(inbox *PlaytestInbox) error {
	// Save the batch before anyone reads it.
	inbox.Printed = false
	if err := w.save(inbox); err != nil {
		return err
	}

	// Print it, and let the next run acknowledge it.
	if err := w.print(inbox.GetBatch()); err != nil {
		return errors.Wrap(err, "print the events")
	}
	inbox.Printed = true
	return w.save(inbox)
}

// acknowledge moves inbox past its batch and empties it.
func (w *PlaytestWatch) acknowledge(inbox *PlaytestInbox) error {
	// Keep the last position the batch names.
	if len(inbox.GetBatch()) == 0 {
		return nil
	}
	for _, event := range inbox.GetBatch() {
		if event.GetPosition() != "" {
			inbox.Position = event.GetPosition()
		}
	}

	// Drop the batch.
	inbox.Batch, inbox.Printed = nil, false
	return w.save(inbox)
}

// save writes inbox to its file.
func (w *PlaytestWatch) save(inbox *PlaytestInbox) error {
	return errors.Wrap(writePrivate(w.inboxPath, inbox), "save the mod's events")
}

// collect waits for one event and returns it with those that follow closely.
// It returns none once events is closed and empty.
func (w *PlaytestWatch) collect(events <-chan *PlaytestEvent) []*PlaytestEvent {
	// Wait for the first event.
	first, ok := <-events
	if !ok {
		return nil
	}

	// Take what follows until the stream is quiet or the batch is full.
	batch := []*PlaytestEvent{first}
	limit := time.After(batchLimit)
	for len(batch) < maxBatch {
		select {
		case event, ok := <-events:
			if !ok {
				return batch
			}
			batch = append(batch, event)
		//gostyle:timer deadline
		case <-time.After(w.settle):
			return batch
		case <-limit:
			return batch
		}
	}
	return batch
}

// read sends the events after position to events, connecting again with
// backoff after each drop. It returns why it cannot continue, or
// context.Canceled once ctx ends.
func (w *PlaytestWatch) read(ctx context.Context, position string, events chan<- *PlaytestEvent) error {
	wait := w.backoff
	for {
		// Follow one connection to its end.
		healthy, lost, err := w.stream(ctx, &position, events)
		if ctx.Err() != nil {
			return context.Canceled
		}
		if err != nil {
			return err
		}

		// Wait before the next one, less after a connection that worked, and
		// spread the readers of a service that restarted.
		w.lost(lost)
		if healthy {
			wait = w.backoff
		}
		select {
		case <-ctx.Done():
			return context.Canceled
		//gostyle:timer backoff
		case <-time.After(wait/2 + rand.N(wait/2+1)):
		}
		wait = min(wait*2, maxBackoff)
	}
}

// stream sends the events of one connection to events and moves position past
// each. healthy reports whether the connection carried anything. lost is why
// it dropped when connecting again can help, and err why it cannot.
func (w *PlaytestWatch) stream(ctx context.Context, position *string, events chan<- *PlaytestEvent) (healthy bool, lost, err error) {
	// End a connection that goes silent.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	silence := time.AfterFunc(w.idle, cancel)
	defer silence.Stop()
	body, lost, err := w.connect(ctx, *position)
	if body == nil {
		return false, lost, err
	}
	defer body.Close()

	// Hand each event on, then resume after it if the connection drops.
	for {
		event, lost, err := readEvent(body)
		if lost != nil || err != nil {
			return healthy, lost, err
		}
		silence.Reset(w.idle)
		healthy = true
		if event == nil {
			continue
		}
		event.clean()
		select {
		case <-ctx.Done():
			return healthy, ctx.Err(), nil
		case events <- event:
		}
		if event.GetPosition() != "" {
			*position = event.GetPosition()
		}
	}
}

// connect asks the service for the events after position and returns the body
// that carries them. Without a body, lost is why when connecting again can
// help, and err why it cannot.
func (w *PlaytestWatch) connect(ctx context.Context, position string) (body io.ReadCloser, lost, err error) {
	// Send the key only to the service that issued it.
	link := w.linked.Link
	if err := CheckOrigin(link.GetOrigin()); err != nil {
		return nil, nil, err
	}

	// Ask for the events after the position, uncompressed so that no proxy
	// holds one back to compress it with the next.
	address := link.GetOrigin() + linkEventsPath + "?" + url.Values{"after": {position}}.Encode()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, nil, err
	}
	request.Header.Set("Authorization", "Bearer "+link.GetKey())
	request.Header.Set("Accept-Encoding", "identity")
	response, err := (&http.Client{CheckRedirect: refuseRedirect}).Do(request)
	if err != nil {
		return nil, errors.Wrap(err, "reach "+link.GetOrigin()), nil
	}
	if response.StatusCode == http.StatusOK {
		return response.Body, nil, nil
	}

	// Tell an ended link and a refusal from a service that is restarting.
	defer response.Body.Close()
	switch status := response.StatusCode; {
	case status == http.StatusUnauthorized:
		return nil, nil, errors.Wrap(ErrLinkEnded, link.GetSlug())
	case status >= 500 || status == http.StatusTooManyRequests || status == http.StatusRequestTimeout:
		return nil, errors.Errorf("%s answered %s", link.GetOrigin(), response.Status), nil
	default:
		data, _ := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
		return nil, nil, refusal(link.GetOrigin(), response.Status, data)
	}
}

// readEvent reads the next event of a stream after its length, or nil for a
// zero length, which only keeps the connection. lost is why the stream dropped
// when connecting again can help, and err why it cannot.
func readEvent(body io.Reader) (event *PlaytestEvent, lost, err error) {
	// Read the length, within the bound on one event.
	var size [4]byte
	if _, err := io.ReadFull(body, size[:]); err != nil {
		return nil, errors.Wrap(err, "read the events"), nil
	}
	length := binary.LittleEndian.Uint32(size[:])
	if length > maxResponseBytes {
		return nil, nil, errors.New("the service sent an event larger than 1 MiB")
	}
	if length == 0 {
		return nil, nil, nil
	}

	// Read and decode the event.
	data := make([]byte, length)
	if _, err := io.ReadFull(body, data); err != nil {
		return nil, errors.Wrap(err, "read the events"), nil
	}
	event = &PlaytestEvent{}
	if err := event.UnmarshalVT(data); err != nil {
		return nil, nil, errors.Wrap(err, "decode an event")
	}
	return event, nil, nil
}
