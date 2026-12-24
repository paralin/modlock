package studio

import (
	"net/http"

	"github.com/pkg/errors"
)

// failure is why a request failed, with the HTTP status it answers.
type failure struct {
	error
	// status is the HTTP status.
	status int
}

// fail returns err as a failure answering status, or nil for a nil err.
func fail(status int, err error) error {
	if err == nil {
		return nil
	}
	return failure{err, status}
}

// answer returns a handler that answers the error respond returns before it
// writes: with a failure's own status, or as an internal error.
func answer(respond func(w http.ResponseWriter, r *http.Request) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := respond(w, r); err != nil {
			failed := failure{err, http.StatusInternalServerError}
			_ = errors.As(err, &failed)
			http.Error(w, err.Error(), failed.status)
		}
	}
}

// writeMessage writes message as the response in the protobuf binary
// encoding.
func writeMessage(w http.ResponseWriter, message interface{ MarshalVT() ([]byte, error) }) error {
	data, err := message.MarshalVT()
	if err != nil {
		return err
	}
	return writeBytes(w, "application/x-protobuf", data)
}

// writeBytes writes data as the response, which cannot fail once it started.
// The archive does not change while the server runs, so the browser may keep
// every answer.
func writeBytes(w http.ResponseWriter, contentType string, data []byte) error {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "max-age=3600")
	_, _ = w.Write(data)
	return nil
}
