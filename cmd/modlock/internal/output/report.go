package output

import (
	"path/filepath"

	"github.com/paralin/modlock/cli"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/publish"
	"github.com/pkg/errors"
)

// Building reports that a build of the project in dir started.
func (p *Printer) Building(dir string) {
	p.report(&cli.Event{Body: &cli.Event_Building{Building: &cli.Building{Dir: dir}}})
}

// Built reports the build of the project in dir that ended with err.
func (p *Printer) Built(dir string, err error) {
	// Describe the result and locate each problem.
	built := &cli.Built{Dir: dir, Ok: err == nil}
	if err != nil {
		built.Error = err.Error()
	}
	var failed *project.CheckError
	if errors.As(err, &failed) {
		built.Diagnostics = failed.Diagnostics
	}
	if p.report(&cli.Event{Body: &cli.Event_Built{Built: built}}) {
		return
	}

	// A person reads the tools' own output for problems, and a session marks
	// each good build.
	p.mu.Lock()
	session := p.session
	p.mu.Unlock()
	if session && err == nil && !p.Brief {
		p.Mark(Done, "built "+filepath.Base(dir))
	}
}

// Published reports a release the provider recorded at location.
func (p *Printer) Published(provider string, release *publish.Release, location string) {
	if p.JSON {
		p.Emit(&cli.Event{Body: &cli.Event_Published{Published: &cli.Published{
			Provider: provider,
			Release:  release,
			Location: location,
		}}})
	}
}

// Linked reports a new playtest link, without its key.
func (p *Printer) Linked(link *publish.Link) {
	// Give a program the fields.
	if p.JSON {
		p.Emit(&cli.Event{Body: &cli.Event_Linked{Linked: &cli.Linked{
			Slug: link.GetSlug(), ModName: link.GetModName(), Repository: link.GetRepository(),
		}}})
		return
	}

	// Tell a person the same.
	p.Note("linked to " + link.GetModName() + " (" + link.GetSlug() + ")")
	if link.GetRepository() != "" {
		p.Note("source: " + link.GetRepository())
	}
}

// Sandbox reports that the session runs in the sandbox, and why.
func (p *Printer) Sandbox(reason string) {
	if p.report(&cli.Event{Body: &cli.Event_Sandbox{Sandbox: &cli.Sandbox{Reason: reason}}}) {
		return
	}
	p.Mark(Limited, reason+"; running the mods in the sandbox, without the game, with a stand-in player")
	p.Field("input", "type a command, such as /hello, and press Enter to send it as the player")
	p.Field("run", RunHint)
}
