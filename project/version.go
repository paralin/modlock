package project

import (
	"runtime/debug"
	"sync"
)

// Version is the Modlock release whose library this program builds mods with.
// The release build of the command line sets it. When it is empty, builds name
// the version of the Modlock module linked into the program, if it has one.
var Version string

// modulePath is the path of the module this package belongs to.
const modulePath = "github.com/paralin/modlock"

// modlockVersion returns the version a build records, or an empty string from
// a source checkout, whose version says nothing about its library.
func modlockVersion() string {
	if Version != "" {
		return Version
	}
	return linkedVersion()
}

// linkedVersion reads the Modlock version a program such as another publisher's
// command line requires. A replaced module has no version of its own.
var linkedVersion = sync.OnceValue(func() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, dep := range info.Deps {
		if dep.Path == modulePath && dep.Replace == nil {
			return dep.Version
		}
	}
	return ""
})
