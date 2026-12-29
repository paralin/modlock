//go:build unix

package scriptc

import (
	"context"
	"fmt"
	"os/exec"
	"syscall"
)

// stackSize is the stack the compiler runs with, in bytes, since it recurses
// into deeply nested syntax: 65520 KiB, the most macOS lets a program ask for.
const stackSize uint64 = 65520 << 10

// Command returns the command that runs the scriptc compiler with args, on a
// stack of stackSize when the hard limit allows one.
func Command(ctx context.Context, compiler string, args ...string) *exec.Cmd {
	// Run it as it is when its stack is large enough or cannot grow.
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_STACK, &limit); err != nil {
		return exec.CommandContext(ctx, compiler, args...)
	}
	size := min(stackSize, uint64(limit.Max)) >> 10
	if size == 0 || size<<10 <= uint64(limit.Cur) {
		return exec.CommandContext(ctx, compiler, args...)
	}

	// Raise the limit in a shell that the compiler then replaces.
	script := fmt.Sprintf(`ulimit -S -s %d 2>/dev/null; exec "$0" "$@"`, size)
	return exec.CommandContext(ctx, "/bin/sh", append([]string{"-c", script, compiler}, args...)...)
}
