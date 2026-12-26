package runstate_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/runstate"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// faultyFS is the real file system that fails the rename of the next save when it is told to:
// the last step of a save, after the new content is on disk.
type faultyFS struct {
	runstate.FS
	fail bool
}

func (f *faultyFS) Rename(oldpath, newpath string) error {
	if f.fail {
		f.fail = false
		return errors.New("injected fault")
	}
	return f.FS.Rename(oldpath, newpath)
}

// fileStore is the file store with the hook of the contract's failed-save case.
type fileStore struct {
	*runstate.FileStore
	fs *faultyFS
}

func (s fileStore) FailNextSave() { s.fs.fail = true }

// TestTheFileStoreKeepsTheStoreContract runs the contract suite (constitution III) against the
// file store on a real directory.
func TestTheFileStoreKeepsTheStoreContract(t *testing.T) {
	teststub.StoreContract(t, func(t *testing.T) teststub.Store {
		fsys := &faultyFS{FS: runstate.OSFS()}
		return fileStore{FileStore: runstate.NewFileStore(fsys, filepath.Join(t.TempDir(), "run")), fs: fsys}
	})
}
