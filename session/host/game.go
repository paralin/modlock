package host

// DeadlockAppID is Deadlock's Steam application ID.
const DeadlockAppID = "1422450"

// Game is the installed game a host runs its server from.
type Game struct {
	// Dir is the Deadlock installation directory.
	Dir string
	// Steam is the Steam installation directory.
	Steam string
	// Libraries lists every Steam library directory. On Linux one holds the
	// Proton that runs the host.
	Libraries []string
}
