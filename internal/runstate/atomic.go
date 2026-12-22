package runstate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// FileName is the name of the state file in the run directory.
const FileName = "state.json"

// FS is the part of the file system a FileStore needs. A test substitutes one that records the
// order of the calls and fails on demand.
type FS interface {
	MkdirAll(path string, perm fs.FileMode) error
	ReadFile(name string) ([]byte, error)
	CreateTemp(dir, pattern string) (TempFile, error)
	Rename(oldpath, newpath string) error
	Remove(name string) error
}

// TempFile is a file being written.
type TempFile interface {
	Write(p []byte) (int, error)
	Sync() error
	Close() error
	Name() string
}

type osFS struct{}

// OSFS is the real file system.
func OSFS() FS { return osFS{} }

func (osFS) MkdirAll(path string, perm fs.FileMode) error { return os.MkdirAll(path, perm) }
func (osFS) ReadFile(name string) ([]byte, error)         { return os.ReadFile(name) }
func (osFS) Rename(oldpath, newpath string) error         { return os.Rename(oldpath, newpath) }
func (osFS) Remove(name string) error                     { return os.Remove(name) }
func (osFS) CreateTemp(dir, pattern string) (TempFile, error) {
	return os.CreateTemp(dir, pattern)
}

// FileStore keeps a state in <dir>/state.json. A save is atomic: the old file stays whole until
// the new one replaces it. It is not safe for concurrent use: the runner saves from one
// goroutine.
type FileStore struct {
	fs  FS
	dir string
}

// NewFileStore returns a store over the directory dir of fsys.
func NewFileStore(fsys FS, dir string) *FileStore { return &FileStore{fs: fsys, dir: dir} }

// Load reads the state. A directory with no state file gives ErrNoState, a file that is not a
// state ErrCorrupt.
func (s *FileStore) Load() (State, error) {
	data, err := s.fs.ReadFile(filepath.Join(s.dir, FileName))
	if errors.Is(err, fs.ErrNotExist) {
		return State{}, ErrNoState
	}
	if err != nil {
		return State{}, fmt.Errorf("reading the run state: %w", err)
	}
	return Decode(data)
}

// Save replaces the state: temporary file in the same directory, write, fsync, close, rename. A
// failure at any step removes the temporary file and leaves the old state as it was.
func (s *FileStore) Save(state State) (err error) {
	data, err := Encode(state)
	if err != nil {
		return err
	}
	if err := s.fs.MkdirAll(s.dir, 0o755); err != nil {
		return fmt.Errorf("creating the run directory: %w", err)
	}
	tmp, err := s.fs.CreateTemp(s.dir, FileName+".*.tmp")
	if err != nil {
		return fmt.Errorf("saving the run state: %w", err)
	}
	defer func() {
		if err != nil {
			_ = s.fs.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("saving the run state: %w", err)
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("saving the run state: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("saving the run state: %w", err)
	}
	if err = s.fs.Rename(tmp.Name(), filepath.Join(s.dir, FileName)); err != nil {
		return fmt.Errorf("saving the run state: %w", err)
	}
	return nil
}
