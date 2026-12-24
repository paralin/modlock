package provide

// Available is what a session can answer from.
type Available struct {
	// Forwarded is whether the session forwards services to an origin.
	Forwarded bool
	// Fixture reports whether the mod's project has a fixture of the service.
	Fixture func(service string) (bool, error)
	// Scores is whether the session answers scores for a mod that declares no
	// boards and has no fixture, as the sandbox does.
	Scores bool
}
