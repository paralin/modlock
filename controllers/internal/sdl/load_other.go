//go:build !darwin && !linux && !(windows && amd64)

package sdl

// loadLib reports SDL3 unavailable on a platform the reader does not load it
// on.
func loadLib() (*Lib, error) {
	return nil, ErrUnavailable
}

// openLib reports SDL3 unavailable on a platform the reader does not load it
// on.
func openLib(string) (*Lib, error) {
	return nil, ErrUnavailable
}
