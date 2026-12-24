package persist

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/paralin/modlock/internal/fsutil"
	"github.com/pkg/errors"
)

const (
	// LockFile is the exclusive process lock in a store directory.
	LockFile = "lock"
	// HolderFile names the process holding LockFile, without arguments.
	HolderFile = "holder"
	// holderBytes bounds what a refused Open reads of HolderFile.
	holderBytes = 512
	// unnamedHolder describes a lock holder that left no name.
	unnamedHolder = "a process that has not named itself"
	// privateMode is the mode of every file the store creates.
	privateMode = 0o600
	// dirMode is the mode of every directory the store creates.
	dirMode = 0o755
)

// storeSet keeps each directory's store, and with it the directory's lock,
// through mod reloads until the process exits. Its mutex serializes opens;
// per-store updates use Store.mtx instead.
type storeSet struct {
	// mtx guards stores, held while a store opens.
	mtx sync.Mutex
	// stores holds each open store by its directory's absolute path.
	stores map[string]*Store
}

// processStores is the set of stores this process has opened.
var processStores = &storeSet{stores: make(map[string]*Store)}

// Open opens or creates the record store in dir and holds an exclusive process
// lock until exit. Returns the existing store if already open in this process,
// or an error naming the locking process if held by another process.
func Open(dir string) (*Store, error) {
	return processStores.open(dir)
}

// open returns the set's store of dir, opening and locking it first if the
// set has none.
func (set *storeSet) open(dir string) (_ *Store, err error) {
	// Return this process's store of dir if it has one.
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	set.mtx.Lock()
	defer set.mtx.Unlock()
	if store := set.stores[abs]; store != nil {
		return store, nil
	}

	// Open the directory once, refusing a link, and do every file operation
	// through it, so neither a link nor a swap after the check redirects the
	// lock, the holder or the records.
	if err := notLink(abs); err != nil {
		return nil, err
	}
	if err := makeDir(abs); err != nil {
		return nil, err
	}
	root, err := openDir(abs)
	if err != nil {
		return nil, err
	}
	var lock *os.File
	defer func() {
		if err != nil {
			if lock != nil {
				_ = lock.Close()
			}
			_ = root.Close()
		}
	}()

	// Acquire the directory lock, or report the process currently holding it.
	lock, err = openFile(root, abs, LockFile, os.O_RDWR|os.O_CREATE, privateMode)
	if err != nil {
		return nil, errors.Wrapf(err, "lock %s", abs)
	}
	if err := fsutil.LockOpen(lock, true, false); err != nil {
		if errors.Is(err, fsutil.ErrLocked) {
			return nil, errors.Errorf("another modlock keeps these records in %s: %s; stop it, then start this one again", abs, holder(root, abs))
		}
		return nil, errors.Wrapf(err, "lock %s", abs)
	}

	// Name this process for the next one by its ID and program name, never
	// its arguments, which may carry a path or a token. Only the next modlock
	// of the same user reads the name.
	name := fmt.Sprintf("process %d, %s", os.Getpid(), filepath.Base(os.Args[0]))
	if err := writeHolder(root, abs, name); err != nil {
		return nil, err
	}

	// Retain the store, its directory and its lock for the process lifetime.
	store := &Store{dir: abs, root: root, lock: lock}
	set.stores[abs] = store
	return store, nil
}

// writeHolder replaces the contents of dir's HolderFile with name. The file
// is opened without truncating and emptied only once it is known to be the
// store's own, so a refused link's target is left as it was. A file an
// older modlock left keeps its mode through the write, so the mode is set too.
func writeHolder(root *os.Root, dir, name string) error {
	// Open the file without emptying it, then replace its text and its mode.
	f, err := openFile(root, dir, HolderFile, os.O_WRONLY|os.O_CREATE, privateMode)
	if err != nil {
		return err
	}
	if err = f.Truncate(0); err == nil {
		_, err = f.WriteString(name)
	}
	if err == nil {
		err = f.Chmod(privateMode)
	}
	return closeKeepingError(f, err)
}

// holder returns the name of the process holding dir's lock, as it wrote it,
// reading no more than holderBytes.
func holder(root *os.Root, dir string) string {
	// Read the name the holder wrote, if any, within its bound.
	f, err := openFile(root, dir, HolderFile, os.O_RDONLY, 0)
	if err != nil {
		return unnamedHolder
	}
	defer f.Close()
	data, _ := io.ReadAll(io.LimitReader(f, holderBytes))
	if len(data) == 0 {
		return unnamedHolder
	}
	return string(data)
}

// closeKeepingError closes f and returns err, or the close's error if err
// is nil.
func closeKeepingError(f *os.File, err error) error {
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

// makeDir creates dir and its missing parents, and syncs the directory
// holding each one it created, so a crash cannot lose the directory under
// records the store already answered for.
func makeDir(dir string) error {
	// Note the directories that do not exist yet, innermost first.
	var missing []string
	for d := dir; filepath.Dir(d) != d; d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil {
			break
		}
		missing = append(missing, d)
	}
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	for _, d := range missing {
		if err := syncDir(filepath.Dir(d), nil); err != nil {
			return err
		}
	}
	return nil
}

// openDir opens dir as the root of every file a store opens. It refuses a
// link at dir, and checks once the directory is open that it is the one at
// dir, so a link swapped in between the check and the open is refused too.
func openDir(dir string) (*os.Root, error) {
	// Open the directory, then confirm it is still the plain directory at dir.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	opened, err := root.Stat(".")
	if err == nil {
		var info os.FileInfo
		if info, err = os.Lstat(dir); err == nil && (!info.IsDir() || !os.SameFile(opened, info)) {
			err = linked(dir)
		}
	}
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	return root, nil
}

// openFile opens name in the store directory root, which is at dir, and
// refuses it unless it is a plain file of the directory's own. The root keeps
// the open inside the directory, but it follows a link that leads to another
// file there, so the file is checked before the open and again after it: a
// link swapped in between is refused before anything is read or written. The
// flag must not truncate, so a refused file is left as it was.
func openFile(root *os.Root, dir, name string, flag int, perm os.FileMode) (*os.File, error) {
	// Refuse a link or any other entry that is not a plain file.
	path := filepath.Join(dir, name)
	if info, err := root.Lstat(name); err == nil && !info.Mode().IsRegular() {
		return nil, linked(path)
	}
	f, err := root.OpenFile(name, flag, perm)
	if err != nil {
		return nil, err
	}

	// The open file must be the plain file the directory names.
	opened, err := f.Stat()
	if err == nil {
		var info os.FileInfo
		if info, err = root.Lstat(name); err == nil && (!info.Mode().IsRegular() || !os.SameFile(opened, info)) {
			err = linked(path)
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// notLink refuses a link at path; a path that does not exist passes, as it
// is made later as a directory of its own.
func notLink(path string) error {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		return err
	case info.Mode()&os.ModeSymlink != 0:
		return linked(path)
	}
	return nil
}

// linked is the error of a store path that is a link or not a plain entry
// of the store's own.
func linked(path string) error {
	return errors.Errorf("persist: %s is a link or not a plain file or directory; Modlock keeps no records through one, so remove it", path)
}
