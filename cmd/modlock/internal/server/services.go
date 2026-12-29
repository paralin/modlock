package server

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paralin/modlock/cmd/modlock/internal/account"
	"github.com/paralin/modlock/cmd/modlock/internal/output"
	"github.com/paralin/modlock/moddata/boards"
	"github.com/paralin/modlock/moddata/persist"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/sandbox"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// thisComputer is the target of a service the command line itself answers.
const thisComputer = "this computer"

// answerer answers one service call the host forwards.
type answerer = func(context.Context, *control.ServiceCall) ([]byte, error)

// services are what answers the mods' service calls in a local server.
type services struct {
	// fixtures is the file that hands the host its fixtures and what to
	// forward, or empty.
	fixtures string
	// answer answers the calls the host forwards.
	answer answerer
	// events takes the host's events, which name the players the calls are
	// for.
	events func(*control.HostEvent)
}

// services names who answers each service the mods call, writing the host's
// fixtures to path. Persist is answered from the projects' files, whatever
// else is forwarded, and scores rank on the mods' boards on this computer
// unless the session forwards services.
func (s *start) services(path string) (*services, error) {
	// Open what answers on this computer.
	forward := strings.TrimSuffix(s.options.Forward, "/")
	records, err := newLocalPersist(s.out, s.mods)
	if err != nil {
		return nil, err
	}
	scores, err := newLocalScores(s.out, s.mods, forward)
	if err != nil {
		return nil, err
	}

	// Hand the host the rest, or have it forward them.
	fixtures, err := writeFixtures(s.out, s.mods, path, forward, records, scores)
	if err != nil {
		return nil, err
	}
	answer, err := forwarder(forward)
	if err != nil {
		return nil, err
	}
	return &services{fixtures, records.answer(scores.answer(answer)), records.follow(scores.follow(s.events))}, nil
}

// projectFixtures is the service fixture directory of the project whose build
// is at path, or empty for a built mod outside a project.
func projectFixtures(path string) string {
	// A project's build sits in its build directory.
	if filepath.Base(path) != project.BuildDir {
		return ""
	}
	dir := filepath.Dir(path)
	if _, err := os.Stat(filepath.Join(dir, project.ManifestFile)); err != nil {
		return ""
	}
	return filepath.Join(dir, sandbox.FixtureDir)
}

// writeFixtures writes the service fixtures of the projects whose builds are
// mods to path, as the host's --fixtures file, and prints which answers each
// service a mod names: a fixture, the local persist store or nobody. A mod
// that declares boards has its scores calls forwarded to this computer,
// where scores ranks them. It returns path, or empty when no mod has a
// fixture. The host refuses to start a mod whose needed service nobody
// provides.
func writeFixtures(out *output.Printer, mods []string, path, forward string, records *localPersist, scores *localScores) (string, error) {
	// Name who answers each service of each mod.
	fixtures := &control.Fixtures{}
	for _, mod := range mods {
		manifest, err := project.ReadManifest(mod)
		if err != nil {
			return "", err
		}
		slug := manifest.GetSlug()
		send := func(service, target string) {
			fixtures.Forwards = append(fixtures.Forwards, &control.Forward{Mod: slug, Service: service, Target: target})
		}
		if scores.declares(slug) {
			send(boards.Service, thisComputer)
		}
		for _, service := range manifest.GetServices() {
			switch name := service.GetName(); {
			case name == persist.Service && records.declares(slug):
				send(name, thisComputer)
			case name == boards.Service && scores.declares(slug):
				// It is forwarded above, whether the mod names it or not.
			case forward != "":
				out.Mark(output.Detail, slug+": service "+name+": forwarded to "+forward)
				send(name, forward)
			default:
				replies, err := readFixture(out, slug, projectFixtures(mod), service)
				if err != nil {
					return "", err
				}
				fixtures.Fixtures = append(fixtures.Fixtures, replies...)
			}
		}
	}

	// Write the file the host reads, or none.
	if len(fixtures.GetFixtures()) == 0 && len(fixtures.GetForwards()) == 0 {
		return "", nil
	}
	data, err := fixtures.MarshalVT()
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", errors.Wrap(err, "write the service fixtures")
	}
	return path, nil
}

// readFixture reads the replies of service from the mod slug's fixture
// directory dir, and prints the fixture or that nobody answers the service.
func readFixture(out *output.Printer, slug, dir string, service *wasm.Service) ([]*control.Fixture, error) {
	// Find the fixture.
	name := service.GetName()
	source, replies, err := sandbox.ReadFixture(dir, name)
	switch {
	case err != nil:
		return nil, err
	case source != "":
		out.Mark(output.Detail, slug+": service "+name+": fixture "+source)
	case service.GetOptional():
		out.Mark(output.Detail, slug+": service "+name+": nobody (optional)")
	default:
		out.Mark(output.Warning, slug+": service "+name+": nobody; the mod needs it, so add "+
			filepath.Join(sandbox.FixtureDir, name+".json"))
	}

	// Keep the replies in method order, so the file is the same each run.
	var fixtures []*control.Fixture
	for _, method := range slices.Sorted(maps.Keys(replies)) {
		fixtures = append(fixtures, &control.Fixture{
			Mod: slug, Service: name, Method: method, Payload: replies[method], Source: source,
		})
	}
	return fixtures, nil
}

// forwarder returns the answerer that forwards service calls to origin with
// the saved modlock login, read again for each call, or that refuses them when
// origin is empty.
func forwarder(origin string) (answerer, error) {
	// Forward only when asked, to a service that keeps the session private.
	if origin == "" {
		return refuseCall, nil
	}
	if err := publish.CheckOrigin(origin); err != nil {
		return nil, errors.Wrap(err, "--forward-services")
	}
	sessionFile, err := account.SessionFile()
	if err != nil {
		return nil, err
	}
	service := &publish.Hyperline{Origin: origin, SessionFile: sessionFile}
	return func(ctx context.Context, call *control.ServiceCall) ([]byte, error) {
		return service.CallService(ctx, &publish.ServiceCall{
			Mod: call.GetMod(), Service: call.GetService(), Method: call.GetMethod(), Payload: call.GetPayload(),
		})
	}, nil
}

// refuseCall answers a call that nothing on this computer takes in a session
// that forwards none.
func refuseCall(context.Context, *control.ServiceCall) ([]byte, error) {
	return nil, errors.New("this session forwards no services")
}
