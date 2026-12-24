// Package mod writes Modlock mods in Go. A mod registers its handlers in an
// init function; modlock-host compiles the module to a sandbox inside the game
// server and calls the handlers on the server's frame thread, one at a time.
//
//	package main
//
//	import "github.com/paralin/modlock/mod"
//
//	func init() {
//		mod.Command("hello", func(p mod.Player, args string) {
//			p.Chat("Hello from Go!")
//		})
//	}
//
//	func main() {}
//
// Build it with:
//
//	GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o hello.wasm
//
// The calls into the game and their types are generated from the schema in
// host.gen.go.
package mod

// defaultRegistry is the module's registration target for package functions.
var defaultRegistry Registry

// Command calls handler when a player types /name in chat. The handler runs
// with the next server frame, before the frame handlers, and receives the
// text after the name, trimmed of surrounding spaces. Registering a name
// again replaces its handler.
func Command(name string, handler func(p Player, args string)) {
	defaultRegistry.RegisterCommand(name, handler)
}

// Serve answers the host's calls to service with handler. Registering a
// service again replaces its handler.
func Serve(service string, handler Service) {
	defaultRegistry.RegisterService(service, handler)
}

// OnPlayers calls handler with each player list the host reports, before the
// event it arrives with. A slot whose generation changed holds a new
// connection.
func OnPlayers(handler func(players []*Connection)) {
	defaultRegistry.OnPlayers(handler)
}
