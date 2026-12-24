//go:build unix

package scriptc

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"testing"
)

// TestCommandRaisesStack checks that the compiler runs on a stack larger than
// the usual limit, with its arguments whole and its signals visible, since a
// build that a signal ends is tried again.
func TestCommandRaisesStack(t *testing.T) {
	// Lower the limit to the usual 8 MiB, which some hosts raise.
	const usual = 8 << 20
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_STACK, &limit); err != nil {
		t.Fatal(err)
	}
	if uint64(limit.Max) < stackSize {
		t.Skipf("the hard stack limit is %d bytes", limit.Max)
	}
	lowered := limit
	lowered.Cur = usual
	if err := syscall.Setrlimit(syscall.RLIMIT_STACK, &lowered); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_STACK, &limit); err != nil {
			t.Error(err)
		}
	})

	// The program sees the raised limit and each argument.
	out, err := Command(t.Context(), "/bin/sh", "-c", `ulimit -S -s; printf '%s|' "$@"`, "sh", "a b", "$c").Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("%d\na b|$c|", stackSize>>10); string(out) != want {
		t.Errorf("the program printed %q, not %q", out, want)
	}

	// A signal that ends the program ends the command.
	var exit *exec.ExitError
	err = Command(t.Context(), "/bin/sh", "-c", "kill -KILL $$").Run()
	if !errors.As(err, &exit) || exit.ExitCode() != -1 {
		t.Errorf("a killed program ended the command with %v", err)
	}
}
