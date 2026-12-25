// Package studio serves Modlock Studio: one web page, built with the Modlock
// library, whose first workspace browses and draws the game's own assets from
// the player's install. Nothing of the game ships with Modlock; the page
// reads every asset through the local server from the files on disk.
package studio

import (
	"embed"
	"net/http"
	"os"

	"github.com/paralin/modlock/session"
)

// webSources keeps Studio's page and protocol together when vendoring.
//
//go:embed web studio.pb.ts
var webSources embed.FS

// Handler returns the page in the directory page and the API of every
// workspace. Without assets, the page still serves and says why it has no
// archive to show. With a render, the page at RenderPage draws its shots.
func Handler(page string, assets *Assets, render *Render) http.Handler {
	// Route the workspaces' API ahead of the page's files.
	mux := http.NewServeMux()
	if assets != nil {
		assets.routes(mux)
	}
	if render != nil {
		render.routes(mux)
	}
	mux.Handle("GET /", http.FileServerFS(os.DirFS(page)))

	// Serve only this computer's own pages.
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !session.Loopback(req) || !session.SameOrigin(req) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, req)
	})
}
