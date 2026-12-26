package procexec

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// pathFixture builds a directory with an executable, a data file, a directory and symlinks.
func pathFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tool"), []byte("#!"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "adir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "tool"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "gone"), filepath.Join(dir, "broken")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLookPathFinds(t *testing.T) {
	dir := pathFixture(t)
	other := t.TempDir()
	tests := []struct {
		name    string
		file    string
		pathEnv string
		want    string
	}{
		{"an executable", "tool", dir, filepath.Join(dir, "tool")},
		{"the first directory that has it", "tool", other + string(os.PathListSeparator) + dir, filepath.Join(dir, "tool")},
		{"a symlink to an executable, as found", "link", dir, filepath.Join(dir, "link")},
		{"an empty element is skipped", "tool", string(os.PathListSeparator) + dir, filepath.Join(dir, "tool")},
		{"a name with a slash is checked as written", filepath.Join(dir, "tool"), "", filepath.Join(dir, "tool")},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := LookPath(tc.file, tc.pathEnv)
			if err != nil {
				t.Fatalf("LookPath error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("LookPath = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLookPathRefuses(t *testing.T) {
	dir := pathFixture(t)
	tests := []struct {
		name    string
		file    string
		pathEnv string
	}{
		{"an absent name", "nothing", dir},
		{"a directory", "adir", dir},
		{"a file that is not executable", "data", dir},
		{"a broken symlink", "broken", dir},
		{"an empty PATH", "tool", ""},
		{"a name with a slash that is not executable", filepath.Join(dir, "data"), dir},
		{"a name with a slash that is a directory", filepath.Join(dir, "adir"), dir},
		{"an empty name", "", dir},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := LookPath(tc.file, tc.pathEnv)
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("LookPath = %q, %v, want ErrNotFound", got, err)
			}
		})
	}
}

func TestLookPathNeverReadsTheProcessPATH(t *testing.T) {
	dir := pathFixture(t)
	t.Setenv("PATH", dir)
	if got, err := LookPath("tool", ""); err == nil {
		t.Fatalf("LookPath found %q through the process's PATH", got)
	}
}

func TestTerminationSignals(t *testing.T) {
	got := TerminationSignals()
	if len(got) != 2 {
		t.Fatalf("TerminationSignals = %v, want exactly two", got)
	}
	seen := map[os.Signal]bool{}
	for _, sig := range got {
		seen[sig] = true
	}
	if !seen[syscall.SIGTERM] || !seen[syscall.SIGINT] {
		t.Fatalf("TerminationSignals = %v, want SIGTERM and SIGINT", got)
	}
	got[0] = syscall.SIGHUP
	if again := TerminationSignals(); again[0] == syscall.SIGHUP {
		t.Fatal("the returned slice is shared between calls")
	}
}
