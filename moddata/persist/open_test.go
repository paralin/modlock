package persist

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	persistpb "github.com/paralin/modlock/src/wasm/persist"
)

// TestOpenReusesStore gives a process one store for a directory, however its
// path is written, and makes the directory with its parents.
func TestOpenReusesStore(t *testing.T) {
	// Open it twice.
	root := t.TempDir()
	dir := filepath.Join(root, "a", "b")
	set := &storeSet{stores: map[string]*Store{}}
	first, err := set.open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer closeStore(t, first)
	again, err := set.open(filepath.Join(root, "a", ".", "b", "c", ".."))
	if err != nil || again != first || first.Dir() != dir {
		t.Errorf("opened %v, %v; want the first store of %s", again, err, dir)
	}

	// The holder is named without arguments, in files for this user alone.
	name, err := os.ReadFile(filepath.Join(dir, HolderFile))
	if err != nil || !strings.HasPrefix(string(name), "process ") || strings.Contains(string(name), string(filepath.Separator)) {
		t.Errorf("the holder is %q, %v", name, err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	for _, file := range []string{HolderFile, LockFile} {
		if info, err := os.Stat(filepath.Join(dir, file)); err != nil || info.Mode().Perm() != privateMode {
			t.Errorf("%s is %v, %v; want mode %o", file, info, err, privateMode)
		}
	}
}

// closeStore releases the directory and the lock a test opened.
func closeStore(t *testing.T, store *Store) {
	t.Helper()
	if err := store.lock.Close(); err != nil {
		t.Error(err)
	}
	if err := store.root.Close(); err != nil {
		t.Error(err)
	}
}

// TestOpenRefusesFile refuses a file in the directory's place and a directory
// in the lock's place, and keeps no store for either.
func TestOpenRefusesFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "locked", LockFile), 0o755); err != nil {
		t.Fatal(err)
	}
	set := &storeSet{stores: map[string]*Store{}}
	for _, name := range []string{"file", "locked", filepath.Join("file", "below")} {
		if store, err := set.open(filepath.Join(dir, name)); err == nil {
			t.Errorf("opened a store at %s in %s", name, store.Dir())
		}
	}
	if len(set.stores) != 0 {
		t.Errorf("kept %d stores", len(set.stores))
	}
}

// TestHolderUnnamed describes a holder that left no name or an empty one, and
// reads no more of a name than its bound.
func TestHolderUnnamed(t *testing.T) {
	dir := t.TempDir()
	store := newStore(dir)
	defer store.root.Close()
	if got := holder(store.root, dir); got != unnamedHolder {
		t.Errorf("without a file the holder is %q", got)
	}
	for text, want := range map[string]string{"": unnamedHolder, "process 7, modlock": "process 7, modlock", strings.Repeat("n", 2*holderBytes): strings.Repeat("n", holderBytes)} {
		if err := os.WriteFile(filepath.Join(dir, HolderFile), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := holder(store.root, dir); got != want {
			t.Errorf("the holder is %q, want %q", got, want)
		}
	}
}

// TestStoreCorruptFile refuses a player's file that does not decode, names it,
// and leaves it as it was rather than starting the player over.
func TestStoreCorruptFile(t *testing.T) {
	// Break the file of one player.
	dir := t.TempDir()
	store := newStore(dir)
	defer store.root.Close()
	path := filepath.Join(dir, playerFile(7))
	if err := os.WriteFile(path, []byte(`{"records":`), 0o600); err != nil {
		t.Fatal(err)
	}

	// Neither a read nor an update gets past it.
	if record, err := store.Get(7, stats); record != nil || err == nil || !strings.Contains(err.Error(), "parse "+path) {
		t.Errorf("read %v, %v; want the file named", record, err)
	}
	if _, _, err := store.Update(7, stats, []*persistpb.Op{add("roundsWon", 1)}, "key"); err == nil {
		t.Error("updated a file that does not decode")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != `{"records":` {
		t.Errorf("the file is now %q, %v", data, err)
	}

	// Another player is unaffected.
	if _, _, err := store.Update(8, stats, []*persistpb.Op{add("roundsWon", 1)}, "key"); err != nil {
		t.Error(err)
	}
}

// TestStoreRefusedUpdate keeps the record, and writes nothing, when an update
// breaks a rule.
func TestStoreRefusedUpdate(t *testing.T) {
	dir := t.TempDir()
	store := newStore(dir)
	defer store.root.Close()
	_, _, err := store.Update(7, stats, []*persistpb.Op{add("roundsWon", -1)}, "key")
	refused(t, err, "adds whole numbers")
	if err := store.write(playerFile(7), make([]byte, FileBytes+1)); err == nil {
		t.Error("wrote a file past the reader's bound")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Errorf("wrote %v, %v", entries, err)
	}
}
