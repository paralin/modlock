package peernet

import (
	"context"
	"time"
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
