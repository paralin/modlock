package play

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/paralin/modlock/boards"
	"github.com/paralin/modlock/internal/provide"
	"github.com/paralin/modlock/internal/report"
	"github.com/paralin/modlock/internal/rules"
	"github.com/paralin/modlock/persist"
	"github.com/paralin/modlock/project"
	"github.com/paralin/modlock/publish"
	"github.com/paralin/modlock/sandbox"
	"github.com/paralin/modlock/src/host_app/control"
	"github.com/paralin/modlock/src/wasm"
	"github.com/pkg/errors"
)

// here is the target of a service this computer answers, as the host logs it.
const here = "this computer"

// services answers the calls that a local server's mods make to services.
// This computer keeps a mod's records in files, so they survive a restart, and
// ranks its boards for the session. An origin answers the rest when the session
// forwards services.
type services struct {
	// send receives what each report to a board ranked.
	send report.Func
	// fixtures is what the host needs to know: the replies it answers with, and
	// the services whose calls it forwards here.
	fixtures *control.Fixtures
	// mods are the mods that keep records or boards here, by slug.
	mods map[string]*local
	// forward is the origin the other calls go to, or nil. It uses the saved
	// sign-in, read again for each call, and never opens a browser.
	forward *publish.Hyperline

	// mu guards the fields below.
	mu sync.Mutex
	// slots are the players in the server, by slot.
	slots map[int32]*control.PlayerJoined
	// names are the names of the players who joined, by Steam account. A name
	// stays after its player leaves, because their scores do.
	names map[uint64]string
}

// local is what this computer keeps for one mod.
type local struct {
	// manifest declares the records and boards.
	manifest *wasm.Manifest
	// records keeps the mod's records, or is nil.
	records *persist.Store
	// boards ranks the mod's scores, or is nil.
	boards *boards.Local
}

// named is one service of a mod, and what a fixture answers for it.
type named struct {
	provide.Service
	// slug is the mod.
	slug string
	// source is the fixture's file.
	source string
	// replies are the fixture's replies by method.
	replies map[string][]byte
}

// newServices decides who answers each service that mods name, and says so. It
// forwards calls to origin with the sign-in in sessionFile when origin is not
// empty. The host refuses to start a mod whose needed service nobody answers.
func newServices(mods []mod, origin, sessionFile string, send report.Func) (*services, error) {
	// Forward only to an origin that keeps the sign-in private.
	origin = strings.TrimSuffix(origin, "/")
	s := &services{
		send:     send,
		fixtures: &control.Fixtures{},
		mods:     map[string]*local{},
		slots:    map[int32]*control.PlayerJoined{},
		names:    map[uint64]string{},
	}
	if origin != "" {
		if err := publish.CheckOrigin(origin); err != nil {
			return nil, errors.Wrap(err, "--forward-services")
		}
		s.forward = &publish.Hyperline{Origin: origin, SessionFile: sessionFile}
	}

	// Find who answers each service.
	var all []named
	for _, each := range mods {
		found, err := findServices(each, origin != "")
		if err != nil {
			return nil, err
		}
		all = append(all, found...)
		s.mods[each.manifest.GetSlug()] = &local{manifest: each.manifest}
	}

	// Open the records, then the boards, and then name the rest.
	for _, each := range mods {
		if len(each.manifest.GetPersist()) != 0 {
			if err := s.openRecords(each); err != nil {
				return nil, err
			}
		}
	}
	for _, one := range all {
		if one.Provider == provide.Here && one.Name == boards.Service {
			s.mods[one.slug].boards = boards.NewLocal()
			send(report.Note(report.Detail, one.slug+": service scores: boards ranked on this computer for the session"))
		}
	}
	for _, one := range all {
		s.add(one, origin)
	}
	return s, nil
}

// findServices returns the services of each, with the replies of its project's
// fixtures.
func findServices(each mod, forwarded bool) ([]named, error) {
	// Read the fixture of each service that needs one.
	slug, dir := each.manifest.GetSlug(), fixtureDir(each.dir)
	fixtures := map[string]named{}
	found, err := provide.Services(each.manifest, provide.Available{Forwarded: forwarded, Fixture: func(name string) (bool, error) {
		source, replies, err := sandbox.ReadFixture(dir, name)
		fixtures[name] = named{source: source, replies: replies}
		return source != "", err
	}})
	if err != nil {
		return nil, err
	}

	// Pair each service with its fixture.
	all := make([]named, len(found))
	for i, service := range found {
		all[i] = named{Service: service, slug: slug, source: fixtures[service.Name].source, replies: fixtures[service.Name].replies}
	}
	return all, nil
}

// add records for the host how one is answered, and says who answers a service
// that this computer does not.
func (s *services) add(one named, origin string) {
	// Forward the call here, or to the origin through here.
	head := one.slug + ": service " + one.Name + ": "
	target := here
	switch one.Provider {
	case provide.Here:
	case provide.Forward:
		target = origin
		s.send(report.Note(report.Detail, head+"forwarded to "+origin))
	case provide.Fixture:
		s.send(report.Note(report.Detail, head+"fixture "+one.source))
	default:
		if one.Optional {
			s.send(report.Note(report.Detail, head+"nobody (optional)"))
		} else {
			s.send(report.Note(report.Warn, head+"nobody; the mod needs it, so add "+filepath.Join(sandbox.FixtureDir, one.Name+".json")))
		}
	}
	if one.Provider == provide.Here || one.Provider == provide.Forward {
		s.fixtures.Forwards = append(s.fixtures.Forwards, &control.Forward{Mod: one.slug, Service: one.Name, Target: target})
	}

	// Keep the replies in method order, so the file is the same each run.
	for _, method := range slices.Sorted(maps.Keys(one.replies)) {
		s.fixtures.Fixtures = append(s.fixtures.Fixtures, &control.Fixture{
			Mod: one.slug, Service: one.Name, Method: method, Payload: one.replies[method], Source: one.source,
		})
	}
}

// openRecords opens the records of each, in a directory for the session when
// it has none, and says where they are.
func (s *services) openRecords(each mod) error {
	// Find the directory.
	slug := each.manifest.GetSlug()
	dir, err := persistDir(each.dir, slug)
	if err != nil {
		return err
	}
	if dir == "" {
		if dir, err = os.MkdirTemp("", "modlock-persist-"); err != nil {
			return err
		}
	}

	// Open it.
	if s.mods[slug].records, err = persist.Open(dir); err != nil {
		return err
	}
	s.send(report.Note(report.Detail, slug+": service persist: kept in "+dir))
	return nil
}

// write writes the file the host answers and forwards by to path, and returns
// path, or empty when the host needs none.
func (s *services) write(path string) (string, error) {
	// Leave out a file that would say nothing.
	if len(s.fixtures.GetFixtures()) == 0 && len(s.fixtures.GetForwards()) == 0 {
		return "", nil
	}

	// Write it.
	data, err := s.fixtures.MarshalVT()
	if err != nil {
		return "", err
	}
	return path, errors.Wrap(os.WriteFile(path, data, 0o644), "write the service fixtures")
}

// follow notes who is in each slot, as the host's event says.
func (s *services) follow(event *control.HostEvent) {
	// Take the player who joined, whose name the boards keep.
	s.mu.Lock()
	defer s.mu.Unlock()
	if joined := event.GetJoined(); joined != nil {
		s.slots[joined.GetSlot()] = joined
		if joined.GetSteamId() != 0 {
			s.names[joined.GetSteamId()] = joined.GetName()
		}
	}

	// Empty the slot of the player who left.
	if left := event.GetLeft(); left != nil {
		delete(s.slots, left.GetSlot())
	}
}

// player returns the Steam account in slot and the generation of its
// connection. A bot has no account. A host too old to name the generation
// reports zero, which persist.Answer refuses.
func (s *services) player(slot int32) (uint64, uint32, bool) {
	s.mu.Lock()
	joined := s.slots[slot]
	s.mu.Unlock()
	return joined.GetSteamId(), joined.GetGeneration(), joined.GetSteamId() != 0
}

// name returns the name the player with steamID joined under, or empty.
func (s *services) name(steamID uint64) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.names[steamID]
}

// answer answers one call the host forwards. Records are always answered here,
// because the host names only a slot, so an origin could not tell whose record
// a call reaches. The host checks each player's connection before it forwards a
// score, so the boards trust the connections they are given.
func (s *services) answer(ctx context.Context, call *control.ServiceCall) ([]byte, error) {
	kept := s.mods[call.GetMod()]
	switch {
	case kept != nil && kept.records != nil && call.GetService() == persist.Service:
		return persist.Answer(kept.records, kept.manifest, s.player, call.GetMethod(), call.GetPayload())
	case kept != nil && kept.boards != nil && call.GetService() == boards.Service:
		reply, line, err := boards.Answer(kept.boards, kept.manifest, nil, s.name, call.GetMethod(), call.GetPayload(), time.Now())
		if err != nil {
			s.send(report.Note(report.Warn, call.GetMod()+": "+err.Error()))
		} else if line != "" {
			s.send(report.Note(report.Detail, call.GetMod()+": "+line))
		}
		return reply, err
	case s.forward != nil:
		return s.forward.CallService(ctx, &publish.ServiceCall{
			Mod: call.GetMod(), Service: call.GetService(), Method: call.GetMethod(), Payload: call.GetPayload(),
		})
	default:
		return nil, errors.New("this session forwards no services")
	}
}

// fixtureDir is the service fixture directory of the project whose build is at
// path, or empty for a built mod outside a project.
func fixtureDir(path string) string {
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

// persistDir is the directory that keeps the records of the mod slug built at
// path: the project's own for a project's build, otherwise one in Modlock's
// configuration directory. Empty keeps them for the session only.
func persistDir(path, slug string) (string, error) {
	// A built mod's manifest is not checked as a project's is, so check the
	// slug before it names a directory.
	if err := rules.Slug(slug); err != nil {
		return "", errors.Wrap(err, "persist")
	}
	if fixtures := fixtureDir(path); fixtures != "" {
		// A checkout can carry .modlock or .modlock/persist as a committed
		// link, which would take the records, the lock and the holder file
		// wherever it leads.
		dir := filepath.Join(filepath.Dir(fixtures), persist.Dir)
		if err := ownDir(filepath.Dir(dir), slug); err != nil {
			return "", err
		}
		return dir, ownDir(dir, slug)
	}

	// Keep a built mod's records in a directory of its own.
	root := configPath("persist")
	if root == "" {
		return "", nil
	}
	dir := filepath.Join(root, slug)
	return dir, ownDir(dir, slug)
}

// ownDir refuses dir, a directory the records of slug are kept in or beneath,
// when it is a link or not a directory. A dir not made yet passes.
func ownDir(dir, slug string) error {
	// Look at dir itself, and not at what a link names.
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return errors.Wrap(err, "persist")
	}

	// Refuse what is not a directory.
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.Errorf("persist: %s is not a directory of its own; remove it to keep the records of %q there", dir, slug)
	}
	return nil
}
