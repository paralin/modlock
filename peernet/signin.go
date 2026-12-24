package peernet

import (
	"context"
	"time"

	"github.com/paralin/modlock/publish"
)

// SignIn is the creator's saved sign-in with the service. An empty Token
// means signed out.
type SignIn struct {
	// Token is the bearer credential.
	Token string
	// Account is the signed-in name.
	Account string
	// Expires is when the service stops taking Token; zero never.
	Expires time.Time
}

// SignInSource is where the peer reads the creator's saved sign-in.
type SignInSource interface {
	// Read returns the saved sign-in, empty while there is none or it
	// expired.
	Read() SignIn
	// Watch calls changed after each change to the saved sign-in until ctx
	// ends.
	Watch(ctx context.Context, changed func()) error
}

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

// _ is a type assertion
var _ SignInSource = SavedSignIn{}
