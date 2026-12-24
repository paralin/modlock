//go:build unix

package scriptc

import (
	"context"
	"fmt"
	"os/exec"
	"syscall"
)

// stackSize is the target child stack limit in bytes (65520 KiB, matching
// macOS hard limit while avoiding stack overflow on deeply nested ASTs).
const stackSize uint64 = 65520 << 10

// Command builds an exec.Cmd for the scriptc compiler, raising the child
// process soft stack limit when the host hard limit permits it.
func Command(ctx context.Context, compiler string, args ...string) *exec.Cmd {
	var limit syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_STACK, &limit); err != nil {
		return exec.CommandContext(ctx, compiler, args...)
	}
	size := min(stackSize, uint64(limit.Max))
	if size>>10 == 0 || size&^1023 <= uint64(limit.Cur) {
		return exec.CommandContext(ctx, compiler, args...)
	}
	script := fmt.Sprintf("ulimit -S -s %d 2>/dev/null; exec \"$0\" \"$@\"", size>>10)
	argv := make([]string, 0, len(args)+3)
	argv = append(argv, "-c", script, compiler)
	argv = append(argv, args...)
	return exec.CommandContext(ctx, "/bin/sh", argv...)
}
