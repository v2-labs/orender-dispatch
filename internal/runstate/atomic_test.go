package runstate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// memFS is a file system in memory that records the calls in order and fails the one it is told
// to, so that a test can interrupt a save between any two of its steps.
type memFS struct {
	files map[string][]byte
	ops   []string
	// failOn is the operation to fail, "create", "write", "sync", "close" or "rename"; "" fails none.
	failOn string
	seq    int
}

var errInjected = errors.New("injected fault")

func newMemFS() *memFS { return &memFS{files: map[string][]byte{}} }

func (m *memFS) note(op string) error {
	m.ops = append(m.ops, op)
	if op == m.failOn {
		return fmt.Errorf("%s: %w", op, errInjected)
	}
	return nil
}

func (m *memFS) MkdirAll(string, fs.FileMode) error { return nil }

func (m *memFS) ReadFile(name string) ([]byte, error) {
	data, ok := m.files[name]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return slices.Clone(data), nil
}

func (m *memFS) CreateTemp(dir, pattern string) (TempFile, error) {
	if err := m.note("create"); err != nil {
		return nil, err
	}
	m.seq++
	name := path.Join(dir, strings.Replace(pattern, "*", fmt.Sprint(m.seq), 1))
	m.files[name] = nil
	return &memFile{m: m, name: name}, nil
}

func (m *memFS) Rename(oldpath, newpath string) error {
	if err := m.note("rename"); err != nil {
		return err
	}
	m.files[newpath] = m.files[oldpath]
	delete(m.files, oldpath)
	return nil
}

func (m *memFS) Remove(name string) error {
	m.ops = append(m.ops, "remove")
	delete(m.files, name)
	return nil
}

type memFile struct {
	m    *memFS
	name string
}

func (f *memFile) Write(p []byte) (int, error) {
	if err := f.m.note("write"); err != nil {
		return 0, err
	}
	f.m.files[f.name] = append(f.m.files[f.name], p...)
	return len(p), nil
}

func (f *memFile) Sync() error  { return f.m.note("sync") }
func (f *memFile) Close() error { return f.m.note("close") }
func (f *memFile) Name() string { return f.name }

func TestASaveWritesATemporaryFileNextToTheStateAndRenamesIt(t *testing.T) {
	m := newMemFS()
	store := NewFileStore(m, "/run dir é")
	if err := store.Save(fullState()); err != nil {
		t.Fatalf("Save: %v", err)
	}
	want := []string{"create", "write", "sync", "close", "rename"}
	if !slices.Equal(m.ops, want) {
		t.Errorf("the calls were %q, want %q", m.ops, want)
	}
	if names := keys(m.files); !slices.Equal(names, []string{"/run dir é/state.json"}) {
		t.Errorf("the files after a save are %q, want only the state file", names)
	}
	got, err := store.Load()
	if err != nil || !reflect.DeepEqual(got, fullState()) {
		t.Errorf("Load = %+v, %v", got, err)
	}
}

func keys(files map[string][]byte) []string {
	var names []string
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func TestAFaultAtAnyStepOfASaveLeavesTheOldStateWholeAndNoTemporaryFile(t *testing.T) {
	old := fullState()
	next := fullState()
	next.RunID = "ffffffffffffffffffffffffffffffff"
	steps := []string{"create", "write", "sync", "close", "rename"}
	for _, step := range steps {
		t.Run(step, func(t *testing.T) {
			m := newMemFS()
			store := NewFileStore(m, "/r")
			if err := store.Save(old); err != nil {
				t.Fatal(err)
			}
			m.failOn = step
			err := store.Save(next)
			if !errors.Is(err, errInjected) {
				t.Fatalf("Save with a fault at %s = %v, want the fault", step, err)
			}
			m.failOn = ""
			got, err := store.Load()
			if err != nil || !reflect.DeepEqual(got, old) {
				t.Errorf("after the fault the state is %+v, %v, want the old one", got, err)
			}
			if names := keys(m.files); !slices.Equal(names, []string{"/r/state.json"}) {
				t.Errorf("files left after a fault at %s: %q", step, names)
			}
		})
	}
	m := newMemFS()
	m.failOn = "rename"
	store := NewFileStore(m, "/r")
	if err := store.Save(old); err == nil {
		t.Fatal("the first save did not fail")
	}
	m.failOn = ""
	if _, err := store.Load(); !errors.Is(err, ErrNoState) {
		t.Errorf("a first save that failed left %v, want ErrNoState", err)
	}
}

func TestLoadSeparatesNoStateFromAFileThatCannotBeUsed(t *testing.T) {
	m := newMemFS()
	store := NewFileStore(m, "/r")
	if _, err := store.Load(); !errors.Is(err, ErrNoState) {
		t.Errorf("Load of nothing = %v, want ErrNoState", err)
	}
	m.files["/r/state.json"] = []byte("{not json")
	if _, err := store.Load(); !errors.Is(err, ErrCorrupt) || errors.Is(err, ErrNoState) {
		t.Errorf("Load of a broken file = %v, want ErrCorrupt", err)
	}
}

func TestTheRealFileSystemKeepsOnlyTheStateFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "run")
	store := NewFileStore(OSFS(), dir)
	if _, err := store.Load(); !errors.Is(err, ErrNoState) {
		t.Fatalf("Load before any save = %v, want ErrNoState", err)
	}
	for i := range 3 {
		s := fullState()
		s.RunID = fmt.Sprintf("%032d", i)
		if err := store.Save(s); err != nil {
			t.Fatalf("Save %d: %v", i, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "state.json" {
		t.Fatalf("the run directory holds %v, %v, want only state.json", entries, err)
	}
	got, err := store.Load()
	if err != nil || got.RunID != fmt.Sprintf("%032d", 2) {
		t.Errorf("Load = %+v, %v", got, err)
	}
	info, _ := entries[0].Info()
	if info.Size() == 0 {
		t.Error("the state file is empty")
	}
}
