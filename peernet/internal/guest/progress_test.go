package guest

import (
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

// TestProgressStreamEndsAStalledWrite closes a stream whose peer reads nothing
// for the quiet time, and keeps one whose peer reads slowly for longer.
func TestProgressStreamEndsAStalledWrite(t *testing.T) {
	// A peer who takes a part now and then receives everything.
	near, far := net.Pipe()
	defer near.Close()
	data := make([]byte, 4*progressPart)
	const quiet = 200 * time.Millisecond
	go func() {
		buffer := make([]byte, progressPart)
		for read := 0; read < len(data); {
			time.Sleep(quiet / 4)
			n, err := near.Read(buffer)
			if err != nil {
				return
			}
			read += n
		}
	}()
	strm := &ProgressStream{Stream: far, Quiet: quiet}
	if n, err := strm.Write(data); err != nil || n != len(data) {
		t.Fatalf("a slow peer got %d bytes, %v", n, err)
	}

	// Once the peer stops, the write fails and the stream is closed.
	if _, err := strm.Write(data); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("a stalled write ended with %v", err)
	}
	if _, err := near.Read(make([]byte, 1)); err == nil {
		t.Fatal("the stalled stream stayed open")
	}
}
