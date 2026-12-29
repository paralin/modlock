//go:build !library

package main

import (
	"context"

	"github.com/pkg/errors"
)

// buildLibrary reports that this build leaves out package js, which holds the
// sources the other commands generate and so must not be needed to run them.
func buildLibrary(context.Context) error {
	return errors.New("run the library command with go run -tags=library ./cmd/modlock-gen library")
}
