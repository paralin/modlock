package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/paralin/modlock/internal/provide"
	"github.com/paralin/modlock/internal/rules"
	"github.com/paralin/modlock/persist"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// FixtureDir is the directory of a mod project that holds its service
// fixtures: one file per service, <name>.json, an object whose keys are the
// service's methods and whose values are each method's reply, sent as that
// JSON's bytes.
const FixtureDir = "services"

// fixture answers one service from a fixture file.
type fixture struct {
	// path is the fixture file.
	path string
	// replies are the replies by method.
	replies map[string]json.RawMessage
}

// provide finds the provider of each service of build's manifest, logs which
// answers each, and keeps the fixtures and records on build. It fails, naming
// the service, when a service the mod needs has no provider.
func (s *Sandbox) provide(path string, build *Build) error {
	// Find the mod's fixtures, if its build has a project.
	var dir string
	if s.config.Fixtures != nil {
		dir = s.config.Fixtures(path)
	}
	build.fixtures = map[string]*fixture{}
	services, err := provide.Services(build.Manifest, provide.Available{Scores: true, Fixture: func(name string) (bool, error) {
		found, err := readFixture(dir, name)
		if found != nil {
			build.fixtures[name] = found
		}
		return found != nil, err
	}})
	if err != nil {
		return err
	}

	// Name each service's provider: the sandbox itself, a fixture or nobody.
	var missing error
	mod := build.Manifest.GetSlug()
	build.providers = make(map[string]provide.Provider, len(services))
	for _, service := range services {
		name := service.Name
		build.providers[name] = service.Provider
		switch {
		case service.Provider == provide.Here && name == persist.Service:
			if err := s.openRecords(path, build); err != nil {
				return err
			}
		case service.Provider == provide.Here:
			if service.Named {
				s.log(mod, "service "+name+": the sandbox")
			}
		case service.Provider == provide.Fixture:
			s.log(mod, "service "+name+": fixture "+build.fixtures[name].path)
		case service.Optional:
			s.log(mod, "service "+name+": nobody (optional)")
		default:
			s.log(mod, "service "+name+": nobody")
			if missing == nil {
				missing = errors.Errorf("the mod needs service %s, which nobody provides here; add %s", name, filepath.Join(FixtureDir, name+".json"))
			}
		}
	}
	return missing
}

// openRecords opens the records of the persist service in the directory of the
// mod built at path, or in one for the session when it has none.
func (s *Sandbox) openRecords(path string, build *Build) error {
	// Find the mod's directory.
	mod, dir, err := build.Manifest.GetSlug(), "", error(nil)
	if s.config.Persist != nil {
		dir, err = s.config.Persist(path, mod)
	}
	if err == nil && dir == "" {
		dir = s.tempRecords[mod]
		if dir == "" {
			if dir, err = os.MkdirTemp("", "modlock-persist-"); err == nil {
				s.tempRecords[mod] = dir
			}
		}
	}
	if err != nil {
		return err
	}

	// Open its records.
	if build.records, err = persist.Open(dir); err != nil {
		return err
	}
	s.log(mod, "service "+persist.Service+": the sandbox, kept in "+dir)
	return nil
}

// ReadFixture reads the fixture of service name in dir: its file and each
// method's reply as compact JSON. The path is empty when dir holds none, so a
// game host can answer from the same files the sandbox does.
func ReadFixture(dir, name string) (string, map[string][]byte, error) {
	// Read the file, if there is one.
	found, err := readFixture(dir, name)
	if err != nil || found == nil {
		return "", nil, err
	}

	// Compact each reply as the sandbox sends it.
	replies := make(map[string][]byte, len(found.replies))
	for method := range found.replies {
		if replies[method], err = found.answer(method); err != nil {
			return "", nil, err
		}
	}
	return found.path, replies, nil
}

// readFixture reads the fixture of service name in dir, or is nil when dir
// holds none.
func readFixture(dir, name string) (*fixture, error) {
	// A service without a fixture file has no fixture; a name that is not one
	// file name never reads outside dir.
	if dir == "" || name == "" || name == "." || name == ".." || filepath.Base(name) != name {
		return nil, nil
	}
	path := filepath.Join(dir, name+".json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.Wrap(err, "read the fixture of service "+name)
	}

	// Read its replies by method.
	replies := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &replies); err != nil {
		return nil, errors.Wrapf(err, "parse %s, an object of replies by method", path)
	}
	return &fixture{path: path, replies: replies}, nil
}

// answer returns the fixture's reply to method as compact JSON, or fails for
// a method it lacks.
func (f *fixture) answer(method string) ([]byte, error) {
	// Find the method's reply.
	reply, ok := f.replies[method]
	if !ok {
		return nil, errors.New("the fixture " + f.path + " has no method " + method)
	}

	// Send it compact.
	var compact bytes.Buffer
	if err := json.Compact(&compact, reply); err != nil {
		return nil, errors.Wrapf(err, "compact %s's reply to %s", f.path, method)
	}
	return compact.Bytes(), nil
}

// serviceCalls holds one mod instance's started service calls. Every
// provider here answers at once, so each call ends in the next frame.
type serviceCalls struct {
	// next is the number of the last call started.
	next uint64
	// ended holds the ends the next frame delivers, in call order.
	ended []*wasm.ServiceRepliedEvent
}

// callService answers request from the provider of its service: the
// sandbox's scores, the mod's records or its fixture. provided is false when
// nobody provides the service. A call the sandbox itself refuses is logged, so
// the mod's author sees why.
func (s *Sandbox) callService(build *Build, request *wasm.ServiceCall) (payload []byte, provided bool, err error) {
	// Rank a score, or read and write the stand-in player's records.
	mod, name, method := build.Manifest.GetSlug(), request.GetService(), request.GetMethod()
	switch provider := build.providers[name]; {
	case provider == provide.Here && name == persist.Service:
		if payload, err = persist.Answer(build.records, build.Manifest, standIn, method, request.GetPayload()); err != nil {
			s.log(mod, "persist "+method+": "+err.Error())
		}
		return payload, true, err
	case provider == provide.Here:
		if payload, err = s.scores(build.Manifest, request); err != nil {
			s.log(mod, err.Error())
		}
		return payload, true, err

	// Answer from the mod's fixture, if it has one.
	case provider == provide.Fixture:
		payload, err = build.fixtures[name].answer(method)
		return payload, true, err
	default:
		return nil, false, errors.New("this host provides no service " + name)
	}
}

// startServiceCall numbers a StartServiceCall and keeps its end for the next
// frame. The provider answers through the same path as a CallService, so a mod
// cannot tell a fixture from another provider; a service nobody provides is
// never asked.
func (s *Sandbox) startServiceCall(from *caller, request *wasm.StartServiceCallRequest) (message, error) {
	// Number the call, refusing one past the bound.
	calls := from.calls
	if len(calls.ended) >= rules.ServiceCalls {
		return nil, errors.Errorf("the mod already holds %d service calls", rules.ServiceCalls)
	}
	calls.next++

	// Ask the provider now, and keep the answer, its refusal or the absence
	// of a provider.
	payload, provided, err := s.callService(from.build, &wasm.ServiceCall{
		Service: request.GetService(),
		Method:  request.GetMethod(),
		Payload: request.GetPayload(),
	})
	event := &wasm.ServiceRepliedEvent{Call: calls.next, Payload: payload}
	switch {
	case !provided:
		event.Failure = wasm.ServiceFailure_SERVICE_FAILURE_UNAVAILABLE
	case err != nil:
		event.Failure = wasm.ServiceFailure_SERVICE_FAILURE_REFUSED
	}
	if err != nil {
		event.Error = err.Error()
	}
	calls.ended = append(calls.ended, event)
	return &wasm.ServiceCallStarted{Call: calls.next}, nil
}

// endCalls delivers the ends of mod's started service calls.
func (s *Sandbox) endCalls(ctx context.Context, mod *running) {
	ended := mod.calls.ended
	mod.calls.ended = nil
	for _, event := range ended {
		if !s.deliver(ctx, mod, "ServiceReplied", event, nil) {
			return
		}
	}
}
