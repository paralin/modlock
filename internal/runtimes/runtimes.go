// Package runtimes holds the sources of the runtimes that TypeScript, Luau
// and Python mods run on. The C++ build compiles all of them; the toolchain
// compiles QuickJS alone where that build is absent.
package runtimes

import "embed"

// QuickJS holds the QuickJS runtime's own source and the boundary it
// includes, laid out as the runtime includes it.
//
//go:embed boundary.h quickjs/runtime.c
var QuickJS embed.FS
