//go:build !windows

package main

import "os"

// enableColor reports that a terminal here handles color codes.
func enableColor(*os.File) bool {
	return true
}

// ownConsole reports false here: only Windows makes a console window for a
// program opened from its file manager.
func ownConsole() bool {
	return false
}
