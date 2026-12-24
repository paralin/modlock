package sdk

import "slices"

// ModulePath is the import root of the schema's files.
const ModulePath = "github.com/paralin/modlock"

// serviceFiles declare the messages of the services a host provides outside
// Modlock, which the handwritten Luau and Python libraries encode for
// callService.
var serviceFiles = []string{"src/wasm/scores/scores.proto"}

// File is one schema file, whose generated package each library imports for the
// messages and enums the file declares.
type File struct {
	// Path is the file's path in the repository, such as
	// src/wasm/players/players.proto.
	Path string
	// Package is its protobuf package, such as modlock.wasm.players.
	Package string
	// GoPath is its Go package's import path.
	GoPath string
	// GoName is its Go package's name.
	GoName string
}

// IsService reports whether f declares the messages of a service outside
// Modlock.
func (f *File) IsService() bool {
	return slices.Contains(serviceFiles, f.Path)
}
