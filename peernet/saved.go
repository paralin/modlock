package peernet

import (
	"context"
	"time"

	"github.com/paralin/modlock/publish"
)

// SavedSignIn is the sign-in modlock login saves at a path for an origin.
type SavedSignIn struct {
	// Path is the saved session file.
	Path string
	// Origin is the service the sign-in is for.
	Origin string
}

// Read returns the saved sign-in for the origin.
func (s SavedSignIn) Read() SignIn {
	saved := publish.SavedSession(s.Path, s.Origin)
	if saved == nil {
		return SignIn{}
	}
	return SignIn{Token: saved.GetToken(), Account: saved.GetName(), Expires: time.UnixMilli(saved.GetExpiresAt())}
}

// Watch calls changed after each save or removal of the session file.
func (s SavedSignIn) Watch(ctx context.Context, changed func()) error {
	return publish.WatchSession(ctx, s.Path, changed)
}

// _ is a type assertion.
var _ SignInSource = SavedSignIn{}
