package sdl

import "sync"

// loaded is the library every session shares, since SDL's state is
// process-wide.
var loaded cache

// Load returns SDL3, loading it from where the platform keeps it the first
// time. A failed load is tried again by the next Load.
func Load() (*Lib, error) {
	return loaded.keep(loadLib)
}

// LoadPath loads the SDL3 library at path for every later Load. It does nothing
// once a load has succeeded.
func LoadPath(path string) error {
	_, err := loaded.keep(func() (*Lib, error) { return openLib(path) })
	return err
}

// cache keeps the first library that loads.
type cache struct {
	// mu guards lib, and runs one load at a time.
	mu sync.Mutex
	// lib is the loaded library, or nil before a load succeeds.
	lib *Lib
}

// keep returns the cached library, or loads one with open, configures it and
// caches it.
func (c *cache) keep(open func() (*Lib, error)) (*Lib, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lib == nil {
		lib, err := open()
		if err != nil {
			return nil, err
		}
		lib.configure()
		c.lib = lib
	}
	return c.lib, nil
}
