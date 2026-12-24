package schema

import "strings"

// ModulePath is the import root of the schema's files.
const ModulePath = "github.com/paralin/modlock"

// boundaryFile declares the Host and Mod services.
const boundaryFile = "src/wasm/wasm.proto"

// sdkFile declares the options and the name rules.
const sdkFile = "src/wasm/sdk/sdk.proto"

// serviceFile declares the messages of a service a host provides outside
// Modlock, which the handwritten Luau and Python libraries encode for
// callService.
const serviceFile = "src/wasm/scores/scores.proto"

// ownDir holds the schemas only the generator reads: the tables, the rules and
// the reports.
const ownDir = "cmd/modlock-gen/schema/"

// sources are the files to compile, whose imports come with them.
var sources = []string{
	boundaryFile, serviceFile, ownDir + "theme.proto", ownDir + "tables.proto", ownDir + "rules.proto", ownDir + "reports.proto",
}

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
	return f.Path == serviceFile
}

// isBoundary reports whether f declares what crosses between the game and a mod,
// which the libraries name, rather than what only the generator reads.
func (f *File) isBoundary() bool {
	return f.Path != sdkFile && !f.isOwn() && !strings.HasPrefix(f.Path, "google/")
}

// isOwn reports whether only the generator reads f.
func (f *File) isOwn() bool {
	return strings.HasPrefix(f.Path, ownDir)
}
