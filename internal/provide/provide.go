// Package provide decides who answers each service a mod calls in a local
// session, in one order for the game and the sandbox.
package provide

import (
	"slices"

	"github.com/paralin/modlock/boards"
	"github.com/paralin/modlock/persist"
	"github.com/paralin/modlock/src/wasm"
)

// Provider is who answers a service.
type Provider int

const (
	// Nobody answers. A mod that needs the service does not start.
	Nobody Provider = iota
	// Here is this computer: the mod's records, or its boards.
	Here
	// Forward is the origin the session forwards services to.
	Forward
	// Fixture is a file of replies in the mod's project.
	Fixture
)

// Service is one service of a mod and who answers it.
type Service struct {
	// Name is the service.
	Name string
	// Provider answers it.
	Provider Provider
	// Named is whether the manifest names the service, instead of only
	// declaring the records or boards it keeps.
	Named bool
	// Optional is whether the mod runs without it.
	Optional bool
}

// Services returns each service manifest names or declares, with its provider:
// records and boards a mod declares are kept here, then come the forwarded
// origin and the project's fixtures. A session that forwards its services
// sends scores to the origin too, but keeps records here, since a forwarded
// call names a slot and not whose record it reaches.
func Services(manifest *wasm.Manifest, available Available) ([]Service, error) {
	// Keep what the mod declares here.
	var services []Service
	keep := func(name string) {
		at := slices.IndexFunc(manifest.GetServices(), func(service *wasm.Service) bool { return service.GetName() == name })
		services = append(services, Service{Name: name, Provider: Here, Named: at >= 0})
	}
	if len(manifest.GetPersist()) != 0 {
		keep(persist.Service)
	}
	if len(manifest.GetBoards()) != 0 && !available.Forwarded {
		keep(boards.Service)
	}

	// Find who answers each other service the mod names.
	kept := func(name string) bool {
		return slices.ContainsFunc(services, func(service Service) bool { return service.Name == name })
	}
	for _, named := range manifest.GetServices() {
		if kept(named.GetName()) {
			continue
		}
		service := Service{Name: named.GetName(), Named: true, Optional: named.GetOptional()}
		found, err := false, error(nil)
		if !available.Forwarded {
			found, err = available.Fixture(service.Name)
		}
		switch {
		case err != nil:
			return nil, err
		case available.Forwarded:
			service.Provider = Forward
		case found:
			service.Provider = Fixture
		case available.Scores && service.Name == boards.Service:
			service.Provider = Here
		}
		services = append(services, service)
	}

	// Answer scores for any other mod too, where the session does.
	if available.Scores && !kept(boards.Service) {
		keep(boards.Service)
	}
	return services, nil
}
