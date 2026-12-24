package persist

import (
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	persistpb "github.com/paralin/modlock/src/wasm/persist"
	"github.com/pkg/errors"
)

// Dir is the directory of a mod project that a local host keeps the mod's
// records in, one file per player.
const Dir = ".modlock/persist"

// FileBytes bounds one player's JSON file: every type's binary record bound,
// its recent keys and envelope, allowing six JSON bytes for each source byte
// when strings and keys contain control characters.
const FileBytes = 6 * (TypeLimit*(RecordBytes+RecentKeys*(UpdateKeyBytes+2)) + 16<<10)

// tempAttempts bounds the names tried for an update's new file.
const tempAttempts = 100

// Store keeps one mod's records in a directory, one file per player, so
// they survive a restart of the host. Each update reads the player's file,
// applies its ops and replaces the file whole, one update at a time, so two
// updates of one record at once both land.
type Store struct {
	// dir holds the files.
	dir string
	// root is dir, opened once; every file is opened through it, never by a
	// path that a link could redirect.
	root *os.Root
	// lock is the directory's exclusive process lock, held while the store is.
	lock *os.File
	// mtx orders the updates, so each reads the file the last one wrote.
	mtx sync.Mutex
}

// Dir returns the directory the store keeps its files in.
func (s *Store) Dir() string {
	return s.dir
}

// playerFile is the file of the player steamID in the store's directory.
func playerFile(steamID uint64) string {
	return strconv.FormatUint(steamID, 10) + ".json"
}

// read returns the file of the player steamID, empty when none is kept. A
// file past FileBytes is refused rather than read.
func (s *Store) read(steamID uint64) (*persistpb.PlayerFile, error) {
	// Open the player's file through the store's directory, never a link.
	name := playerFile(steamID)
	path := filepath.Join(s.dir, name)
	f, err := openFile(s.root, s.dir, name, os.O_RDONLY, 0)
	if errors.Is(err, os.ErrNotExist) {
		return &persistpb.PlayerFile{SteamId: steamID}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	// Read it within its bound and parse it as the store wrote it.
	data, err := io.ReadAll(io.LimitReader(f, FileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > FileBytes {
		return nil, errors.Errorf("%s is past the %d bytes a player's records may take", path, FileBytes)
	}
	file := &persistpb.PlayerFile{}
	if err := file.UnmarshalJSON(data); err != nil {
		return nil, errors.Wrapf(err, "parse %s", path)
	}
	file.SteamId = steamID
	return file, nil
}

// Get returns the player steamID's record of recordType, empty for one never
// written.
func (s *Store) Get(steamID uint64, recordType *persistpb.RecordType) (*persistpb.Record, error) {
	file, err := s.read(steamID)
	if err != nil {
		return nil, err
	}
	return recordOf(file.GetRecords()[recordType.GetName()]), nil
}

// Update applies ops to the player steamID's record of recordType, as Apply
// does, and keeps the result. It returns the record after the update and
// whether the update's key made it a repeat.
func (s *Store) Update(steamID uint64, recordType *persistpb.RecordType, ops []*persistpb.Op, updateKey string) (*persistpb.Record, bool, error) {
	// Read the player's file and apply the update to its record.
	s.mtx.Lock()
	defer s.mtx.Unlock()
	file, err := s.read(steamID)
	if err != nil {
		return nil, false, err
	}
	name := recordType.GetName()
	next, repeated, err := Apply(recordType, file.GetRecords()[name], ops, updateKey)
	if err != nil {
		return recordOf(next), repeated, err
	}

	// The update a resend repeats may have renamed its file in and then
	// failed to sync the directory, so sync it before answering.
	if repeated {
		if err := syncDir(s.dir, s.root); err != nil {
			return nil, false, err
		}
		return recordOf(next), true, nil
	}

	// Replace the file whole, so a crash leaves the old file or the new.
	if file.Records == nil {
		file.Records = map[string]*persistpb.StoredRecord{}
	}
	file.Records[name] = next
	data, err := file.MarshalJSON()
	if err != nil {
		return nil, false, err
	}
	return recordOf(next), false, s.write(playerFile(steamID), data)
}

// write replaces the file target with data through a file beside it, and
// returns once both the data and the replace would survive an OS crash or
// power loss.
func (s *Store) write(target string, data []byte) error {
	// Never acknowledge a file the reader's bound would make unreadable.
	if len(data) > FileBytes {
		return refuse("a player's encoded persist records are up to %d bytes", FileBytes)
	}

	// Write and sync a new file in the same directory, so readers see the
	// old or the new file whole.
	temp, tempName, err := s.createTemp()
	if err != nil {
		return err
	}
	defer s.root.Remove(tempName)
	if _, err = temp.Write(data); err == nil {
		err = temp.Sync()
	}
	if err := closeKeepingError(temp, err); err != nil {
		return err
	}

	// Answer only once the new name is durable too. A failure past the
	// rename may leave the update kept, as a lost answer does; a resend with
	// the same update key counts once.
	return replace(s.root, s.dir, tempName, target)
}

// createTemp creates a new file for an update in the store's directory. The
// name is new each time it is created exclusively, so nothing already in the
// directory, a link included, is opened or followed.
func (s *Store) createTemp() (*os.File, string, error) {
	for range tempAttempts {
		tempName := ".update-" + strconv.FormatUint(rand.Uint64(), 36)
		f, err := s.root.OpenFile(tempName, os.O_RDWR|os.O_CREATE|os.O_EXCL, privateMode)
		if !errors.Is(err, os.ErrExist) {
			return f, tempName, err
		}
	}
	return nil, "", errors.Errorf("persist: no new update file could be made in %s", s.dir)
}

// recordOf returns stored's record, or an empty one.
func recordOf(stored *persistpb.StoredRecord) *persistpb.Record {
	record := stored.GetRecord()
	if record == nil {
		record = &persistpb.Record{}
	}
	return record
}
