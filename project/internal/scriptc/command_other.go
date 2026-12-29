//go:build !unix

package scriptc

import (
	"context"
	"os/exec"
)

// Command returns the command that runs the scriptc compiler with args.
func Command(ctx context.Context, compiler string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, compiler, args...)
}
