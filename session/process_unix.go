//go:build !windows

package session

import (
	"os"
	"syscall"
)

// ownGroup starts a process in a group of its own, which a Ctrl-C at the
// terminal does not reach.
func ownGroup() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}

// killGroup kills process and every process in the group it leads, unless
// process has ended.
func killGroup(process *os.Process) {
	// A process already waited for no longer holds its number, which another
	// group may have by now.
	if process.Signal(syscall.Signal(0)) == nil {
		_ = syscall.Kill(-process.Pid, syscall.SIGKILL)
	}
}
