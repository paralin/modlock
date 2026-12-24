package fsutil

import (
	"os"
	"time"
)

const (
	// retryWindow bounds how long Retry keeps trying a busy file.
	retryWindow = 5 * time.Second
	// firstWait is the wait after the first refusal; it doubles up to maxWait.
	firstWait = 25 * time.Millisecond
	// maxWait bounds the wait between attempts.
	maxWait = 500 * time.Millisecond
)

// Retry runs op, and runs it again while Windows refuses it because another
// process holds the file, for up to five seconds. A game reading its
// configuration or a scanner opening a new file holds one for a moment, and
// Windows reports no event when it lets go. Other systems never refuse, so op
// runs once there. Retry returns op's last error. When op fails it must leave
// the file as it found it, as a whole read, write or rename does.
func Retry(op func() error) error {
	deadline := time.Now().Add(retryWindow)
	for wait := firstWait; ; wait = min(wait*2, maxWait) {
		err := op()
		if err == nil || !busy(err) || time.Now().Add(wait).After(deadline) {
			return err
		}
		//gostyle:timer backoff
		time.Sleep(wait)
	}
}

// Rename renames oldpath to newpath as os.Rename does, retrying as Retry does
// while another process holds either one.
func Rename(oldpath, newpath string) error {
	return Retry(func() error { return os.Rename(oldpath, newpath) })
}
