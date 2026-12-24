package main

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// enableColor turns on the console's handling of color codes, which older
// Windows consoles leave off, and reports whether it is on.
func enableColor(f *os.File) bool {
	var mode uint32
	handle := windows.Handle(f.Fd())
	if err := windows.GetConsoleMode(handle, &mode); err != nil {
		return false
	}
	return windows.SetConsoleMode(handle, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) == nil
}

// getConsoleProcessList is the Windows call that lists the processes
// attached to this process's console.
var getConsoleProcessList = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleProcessList")

// ownConsole reports whether this process is the only one attached to its
// console. That is the case when a person opens the program from Explorer:
// Windows makes a console window for it, which closes when the program ends.
// A program started from a terminal shares the console with its shell.
func ownConsole() bool {
	var processes [2]uint32
	count, _, _ := getConsoleProcessList.Call(uintptr(unsafe.Pointer(&processes[0])), uintptr(len(processes)))
	return count == 1
}
