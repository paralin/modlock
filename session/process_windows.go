package session

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// ownGroup starts a process in a group of its own, which a Ctrl-C in the
// console does not reach.
func ownGroup() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
}

// killGroup kills process. The host starts no process of its own on Windows.
func killGroup(process *os.Process) {
	_ = process.Kill()
}
