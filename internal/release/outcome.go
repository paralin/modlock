package release

import (
	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/src/wasm"
)

// Outcome is a finished release.
type Outcome struct {
	// Slug is the mod's slug.
	Slug string
	// Name is the mod's slug and version.
	Name string
	// Release is what the service recorded, or nil for another place.
	Release *publish.Release
	// Location is the zip's path or the GitHub release's tag, or empty for the
	// service.
	Location string
}

// outcome names the release of the mod manifest describes.
func outcome(manifest *wasm.Manifest) *Outcome {
	return &Outcome{Slug: manifest.GetSlug(), Name: manifest.GetSlug() + " " + manifest.GetVersion()}
}

// published reports done, which went to provider.
func published(provider string, done *Outcome) report.Report {
	return report.Event(&cli.Event{Body: &cli.Event_Published{Published: &cli.Published{
		Provider: provider,
		Release:  done.Release,
		Location: done.Location,
	}}})
}
