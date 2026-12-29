package sandbox

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/paralin/modlock/moddata/boards"
	"github.com/paralin/modlock/moddata/persist"
	"github.com/paralin/modlock/sandbox/hostcall"
	"github.com/paralin/modlock/src/wasm"
	scorespb "github.com/paralin/modlock/src/wasm/scores"
	"github.com/pkg/errors"
)

// FixtureDir is the directory of a mod project that holds its service
// fixtures: one file per service, <name>.json, an object whose keys are the
// service's methods and whose values are each method's reply, sent as that
// JSON's bytes.
const FixtureDir = "services"

// maxServiceCalls bounds the calls a mod starts between frames, as the host
// does.
const maxServiceCalls = 256

// provider answers the calls of one service.
type provider func(method string, payload []byte) ([]byte, error)

// services answers the service calls of one mod instance. Every provider here
// answers at once, so each started call ends in the next frame.
type services struct {
	// providers answer the services somebody provides, by name.
	providers map[string]provider
	// started is the number of the last call started.
	started uint64
	// ended holds the ends the next frame delivers, in call order.
	ended []*wasm.ServiceRepliedEvent
}

// newServices finds what answers each service manifest names and logs it: the
// sandbox itself, a fixture of the project whose build is at path, or nobody.
// It fails, naming the service, when nobody provides one the mod needs.
func newServices(h *host, path string, manifest *wasm.Manifest) (*services, error) {
	// Answer scores, and records when the manifest declares any.
	log := func(text string) { h.log(manifest.GetSlug(), text) }
	s := &services{providers: map[string]provider{boards.Service: h.scores.provider(manifest, log)}}
	if len(manifest.GetPersist()) != 0 {
		store, err := h.records.open(path, manifest.GetSlug())
		if err != nil {
			return nil, err
		}
		s.providers[persist.Service] = recordsProvider(store, manifest, log)
		log("service " + persist.Service + ": the sandbox, kept in " + store.Dir())
	}

	// Name what answers each other service from the project's fixtures.
	var fixtures string
	if h.config.Fixtures != nil {
		fixtures = h.config.Fixtures(path)
	}
	var missing error
	for _, service := range manifest.GetServices() {
		name := service.GetName()
		if s.providers[name] != nil {
			if name == boards.Service {
				log("service " + name + ": the sandbox")
			}
			continue
		}
		file, replies, err := ReadFixture(fixtures, name)
		switch {
		case err != nil:
			return nil, err
		case file != "":
			log("service " + name + ": fixture " + file)
			s.providers[name] = fixtureProvider(file, replies)
		case service.GetOptional():
			log("service " + name + ": nobody (optional)")
		default:
			log("service " + name + ": nobody")
			if missing == nil {
				missing = errors.Errorf("the mod needs service %s, which nobody provides here; add %s", name, filepath.Join(FixtureDir, name+".json"))
			}
		}
	}
	return s, missing
}

// call answers a CallService. A service nobody provides fails, so a mod takes
// its path for a host without the service.
func (s *services) call(request *wasm.ServiceCall) (hostcall.Message, error) {
	// Find the provider.
	provide := s.providers[request.GetService()]
	if provide == nil {
		return nil, errNoService(request.GetService())
	}

	// Ask it.
	payload, err := provide(request.GetMethod(), request.GetPayload())
	if err != nil {
		return nil, err
	}
	return &wasm.ServiceReply{Payload: payload}, nil
}

// start numbers a StartServiceCall and keeps its end for the next frame: the
// answer, the provider's refusal, or that nobody provides the service.
func (s *services) start(request *wasm.StartServiceCallRequest) (hostcall.Message, error) {
	// Refuse a call past the bound.
	if len(s.ended) >= maxServiceCalls {
		return nil, errors.New("the mod already holds " + strconv.Itoa(maxServiceCalls) + " service calls")
	}
	s.started++

	// Ask the provider now and keep what it says.
	end := &wasm.ServiceRepliedEvent{Call: s.started}
	if provide := s.providers[request.GetService()]; provide == nil {
		end.Failure = wasm.ServiceFailure_SERVICE_FAILURE_UNAVAILABLE
		end.Error = errNoService(request.GetService()).Error()
	} else if payload, err := provide(request.GetMethod(), request.GetPayload()); err != nil {
		end.Failure = wasm.ServiceFailure_SERVICE_FAILURE_REFUSED
		end.Error = err.Error()
	} else {
		end.Payload = payload
	}
	s.ended = append(s.ended, end)
	return &wasm.ServiceCallStarted{Call: s.started}, nil
}

// takeEnded returns the ends of the calls started since it last ran.
func (s *services) takeEnded() []*wasm.ServiceRepliedEvent {
	ended := s.ended
	s.ended = nil
	return ended
}

// errNoService says that nobody provides service.
func errNoService(service string) error {
	return errors.New("this host provides no service " + service)
}

// ReadFixture reads the fixture of service name in dir: its file and each
// method's reply as compact JSON. The path is empty when dir holds none, so a
// game host can answer from the same files the sandbox does.
func ReadFixture(dir, name string) (string, map[string][]byte, error) {
	// Read the file, if there is one; a name that is not one file name never
	// reads outside dir.
	if dir == "" || name == "" || name == "." || name == ".." || filepath.Base(name) != name {
		return "", nil, nil
	}
	path := filepath.Join(dir, name+".json")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, errors.Wrap(err, "read the fixture of service "+name)
	}

	// Compact its replies by method.
	stored := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &stored); err != nil {
		return "", nil, errors.Wrapf(err, "parse %s, an object of replies by method", path)
	}
	replies := make(map[string][]byte, len(stored))
	for method, reply := range stored {
		var compact bytes.Buffer
		if err := json.Compact(&compact, reply); err != nil {
			return "", nil, errors.Wrapf(err, "compact %s's reply to %s", path, method)
		}
		replies[method] = compact.Bytes()
	}
	return path, replies, nil
}

// fixtureProvider answers each method with its reply in the fixture file.
func fixtureProvider(file string, replies map[string][]byte) provider {
	return func(method string, _ []byte) ([]byte, error) {
		reply, ok := replies[method]
		if !ok {
			return nil, errors.New("the fixture " + file + " has no method " + method)
		}
		return reply, nil
	}
}

// records opens the records mods keep through the persist service, and holds
// those that last only the session.
type records struct {
	// config names the directory of a mod's records, or is nil; see
	// Config.Persist.
	config func(path, slug string) (string, error)
	// temporary holds the directory of each mod's records that last only the
	// session, by slug. close removes them.
	temporary map[string]string
}

// open opens the records of the mod slug, whose build is at path, in the
// directory the config gives it, or in a temporary one the session's instances
// of the mod share when it gives none.
func (r *records) open(path, slug string) (*persist.Store, error) {
	// Use the config's directory if it names one.
	if r.config != nil {
		dir, err := r.config(path, slug)
		if err != nil {
			return nil, err
		}
		if dir != "" {
			return persist.Open(dir)
		}
	}

	// Use the mod's temporary directory, made for its first instance.
	dir := r.temporary[slug]
	if dir == "" {
		var err error
		if dir, err = os.MkdirTemp("", "modlock-persist-"); err != nil {
			return nil, err
		}
		r.temporary[slug] = dir
	}
	return persist.Open(dir)
}

// close removes the records that last only the session, once its mods stopped,
// and logs one it cannot remove.
func (r *records) close(log func(mod, text string)) {
	for slug, dir := range r.temporary {
		if err := os.RemoveAll(dir); err != nil {
			log(slug, "service "+persist.Service+": "+err.Error())
		}
	}
}

// recordsProvider answers the persist service from store, for the stand-in
// player alone. It logs a refused call, so the mod's author sees why.
func recordsProvider(store *persist.Store, manifest *wasm.Manifest, log func(text string)) provider {
	return func(method string, payload []byte) ([]byte, error) {
		reply, err := persist.Answer(store, manifest, standIn, method, payload)
		if err != nil {
			log("persist " + method + ": " + err.Error())
		}
		return reply, err
	}
}

// scoreboard answers the scores service as a host without a backend: Bind
// vouches for the stand-in player, Report and Match rank scores on the mod's
// boards for the session, and Read pages them back, by the rules a published
// board keeps.
type scoreboard struct {
	// binder vouches for the connections Bind takes.
	binder boards.Binder
	// boards ranks each mod's scores, by slug.
	boards map[string]*boards.Local
}

// newScoreboard returns a scoreboard with no scores.
func newScoreboard() *scoreboard {
	return &scoreboard{binder: boards.Binder{Seat: standIn}, boards: map[string]*boards.Local{}}
}

// provider answers the scores calls of the mod manifest describes. It logs
// each report, and why it refused a call, so the mod's author sees both.
func (b *scoreboard) provider(manifest *wasm.Manifest, log func(text string)) provider {
	return func(method string, payload []byte) ([]byte, error) {
		reply, line, err := b.answer(manifest, method, payload)
		if err != nil {
			line = err.Error()
		}
		if line != "" {
			log(line)
		}
		return reply, err
	}
}

// answer answers one scores call. Besides the reply it returns a line that
// says what a report ranked.
func (b *scoreboard) answer(manifest *wasm.Manifest, method string, payload []byte) ([]byte, string, error) {
	// Bind answers with the connection's proof.
	if method == "Bind" {
		conn := &scorespb.ScoreConnection{}
		if err := conn.UnmarshalVT(payload); err != nil {
			return nil, "", errors.New("the score connection is malformed")
		}
		bound, err := b.binder.Bind(conn)
		if err != nil {
			return nil, "", err
		}
		reply, err := bound.MarshalVT()
		return reply, "", err
	}

	// Rank or read on the mod's own boards.
	local := b.boards[manifest.GetSlug()]
	if local == nil {
		local = boards.NewLocal()
		b.boards[manifest.GetSlug()] = local
	}
	return boards.Answer(local, manifest, &b.binder, standInName, method, payload, time.Now())
}

// standInName names the stand-in player on a board.
func standInName(steamID uint64) string {
	if steamID == player.GetSteamId() {
		return player.GetName()
	}
	return ""
}
