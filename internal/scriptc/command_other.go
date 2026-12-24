//go:build !unix

package scriptc

import (
	"context"
	"os/exec"
)

// Command builds an exec.Cmd for the scriptc compiler.
func Command(ctx context.Context, compiler string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, compiler, args...)
}
