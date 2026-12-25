package guest

import (
	"time"

	"github.com/s4wave/spacewave/net/stream"
)

// progressPart is the most one deadline of a ProgressStream covers, so a large
// message on a slow link needs only to keep moving.
const progressPart = 64 << 10

// ProgressStream is a stream that ends once the peer takes nothing for Quiet
// while a write waits. An idle stream has no write waiting and stays open.
type ProgressStream struct {
	stream.Stream
	// Quiet is the longest a write waits without progress.
	Quiet time.Duration
}

// Write writes data in parts of at most progressPart, each within Quiet, and
// closes the stream when one fails.
func (s *ProgressStream) Write(data []byte) (int, error) {
	written := 0
	for written < len(data) {
		// Give the next part its own deadline.
		if err := s.SetWriteDeadline(time.Now().Add(s.Quiet)); err != nil {
			return written, err
		}
		n, err := s.Stream.Write(data[written:min(len(data), written+progressPart)])
		written += n
		if err != nil {
			_ = s.Close()
			return written, err
		}
	}
	return written, nil
}

// _ is a type assertion.
var _ stream.Stream = (*ProgressStream)(nil)
