package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// shellStart is one place where a file starts a shell or could.
type shellStart struct {
	Path string
	Line int
	Why  string
}

func (s shellStart) String() string { return fmt.Sprintf("%s:%d: %s", s.Path, s.Line, s.Why) }

// The packages that may import os/exec and syscall: procexec is the one place the tool starts a
// process and sets a process group, and teststub is the stub the tests start in place of
// openRender, which must spawn a grandchild, ignore SIGTERM and die by a signal (A-4, A-5). Each
// is matched by its exact directory, never by prefix.
const (
	procexecDir = "internal/procexec"
	teststubDir = "internal/teststub"
)

// shellPrograms are the programs a call may not start, by base name.
var shellPrograms = []string{"sh", "bash", "zsh"}

// isShellProgram reports whether program names a shell: its base name is sh, bash or zsh (so
// sh, /bin/sh and ./bash, and not shell or /opt/bashful).
func isShellProgram(program string) bool {
	return slices.Contains(shellPrograms, path.Base(program))
}

// findShellStarts reports where a file of the module could start a shell (FR-018, FR-048): a call
// of exec.Command or exec.CommandContext whose program is a shell or that is given an argument
// -c, and an import of os/exec or syscall in a non-test file outside internal/procexec. The files
// of internal/teststub itself are exempt, and no file of any other directory, a subdirectory or
// a longer name included.
func findShellStarts(files []parsedFile) []shellStart {
	var starts []shellStart
	for _, f := range files {
		dir := path.Dir(f.Path)
		if dir == teststubDir {
			continue
		}
		if !strings.HasSuffix(f.Path, "_test.go") && dir != procexecDir {
			for _, spec := range f.AST.Imports {
				if value, err := strconv.Unquote(spec.Path.Value); err == nil && (value == "os/exec" || value == "syscall") {
					starts = append(starts, shellStart{f.Path, f.Fset.Position(spec.Pos()).Line, "imports " + value + ", which only internal/procexec may"})
				}
			}
		}
		for _, call := range []struct {
			fn      string
			program int // the index of the program among the arguments
		}{{"Command", 0}, {"CommandContext", 1}} {
			for _, site := range callsOf(f, "os/exec", call.fn) {
				var why []string
				if call.program < len(site.Args) && isShellProgram(site.Args[call.program]) {
					why = append(why, "starts the shell "+strconv.Quote(site.Args[call.program]))
				}
				if slices.Contains(site.Args, "-c") {
					why = append(why, `passes the argument "-c"`)
				}
				if len(why) > 0 {
					starts = append(starts, shellStart{f.Path, site.Line, "exec." + call.fn + " " + strings.Join(why, " and ")})
				}
			}
		}
	}
	return starts
}

// moduleRoot is the directory of the module's go.mod, found from the test's own directory.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test's directory")
		}
		dir = parent
	}
}

// startsIn parses the synthetic files (module-relative path to source) and scans them.
func startsIn(t *testing.T, files map[string]string) []shellStart {
	t.Helper()
	root := writeModule(t, files)
	parsed, err := parseModule(root, true)
	if err != nil {
		t.Fatalf("parseModule: %v", err)
	}
	return findShellStarts(parsed)
}

// The synthetic sources are string literals, so a scan of this file finds nothing in them.
const (
	execImporter = "package p\n\nimport \"os/exec\"\n\nfunc f(name string) { _ = exec.Command(name) }\n"
	cleanSource  = "package p\n\nimport \"fmt\"\n\nfunc f() { fmt.Println(\"hello\") }\n"
	syscallUser  = "package p\n\nimport \"syscall\"\n\nvar s = syscall.SIGTERM\n"
)

func TestFindShellStartsOnSyntheticSource(t *testing.T) {
	// A call is scanned in internal/procexec, where the imports are allowed, so that only the call
	// is counted; an import is scanned in internal/other.
	const callsIn, importsIn = "internal/procexec/x.go", "internal/other/x.go"
	tests := []struct {
		name   string
		source string
		want   int
	}{
		{"exec.Command of sh", "package p\n\nimport \"os/exec\"\n\nfunc f() { _ = exec.Command(\"sh\", \"x\") }\n", 1},
		{"exec.Command of bash", "package p\n\nimport \"os/exec\"\n\nfunc f() { _ = exec.Command(\"bash\") }\n", 1},
		{"exec.Command of zsh", "package p\n\nimport \"os/exec\"\n\nfunc f() { _ = exec.Command(\"zsh\") }\n", 1},
		{"exec.Command of a path ending in /sh", "package p\n\nimport \"os/exec\"\n\nfunc f() { _ = exec.Command(\"/usr/bin/sh\") }\n", 1},
		{"exec.CommandContext of sh", "package p\n\nimport \"os/exec\"\n\nfunc f(ctx int) { _ = exec.CommandContext(nil, \"sh\") }\n", 1},
		{"an argument -c of a program that is not a shell", "package p\n\nimport \"os/exec\"\n\nfunc f() { _ = exec.Command(\"tool\", \"-c\", \"x\") }\n", 1},
		{"an argument -c of CommandContext", "package p\n\nimport \"os/exec\"\n\nfunc f() { _ = exec.CommandContext(nil, \"tool\", \"-c\") }\n", 1},
		{"a program named like a longer word is not a shell", "package p\n\nimport \"os/exec\"\n\nfunc f() { _ = exec.Command(\"shell\"); _ = exec.Command(\"/opt/bashful\") }\n", 0},
		{"an import of os/exec outside procexec", execImporter, 1},
		{"an import of syscall outside procexec", syscallUser, 1},
		{"a clean file", cleanSource, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			place := callsIn
			if strings.Contains(tc.name, "import") || tc.name == "a clean file" {
				place = importsIn
			}
			got := startsIn(t, map[string]string{place: tc.source})
			if len(got) != tc.want {
				t.Fatalf("starts = %v, want %d", got, tc.want)
			}
			for _, s := range got {
				if s.Path != place || s.Line == 0 || s.Why == "" {
					t.Errorf("a start without its place and reason: %+v", s)
				}
			}
		})
	}
}

func TestTheShellScanExemptsOnlyTheTeststubDirectoryAndProcexecImports(t *testing.T) {
	tests := []struct {
		path      string
		source    string
		wantFound bool
	}{
		{"internal/other/x.go", execImporter, true},
		{"internal/teststub/x.go", execImporter, false},
		{"internal/teststub/sub/x.go", execImporter, true},
		{"internal/teststubx/x.go", execImporter, true},
		{"internal/teststub/x.go", syscallUser, false},
		{"internal/teststub/sub/x.go", syscallUser, true},
		{"internal/procexec/x.go", execImporter, false},
		{"internal/procexec/x.go", syscallUser, false},
		{"internal/procexec/sub/x.go", execImporter, true},
		{"internal/procexecx/x.go", syscallUser, true},
		{"x.go", execImporter, true},
	}
	for _, tc := range tests {
		t.Run(tc.path+" "+strings.Fields(tc.source)[3], func(t *testing.T) {
			got := startsIn(t, map[string]string{tc.path: tc.source})
			if (len(got) > 0) != tc.wantFound {
				t.Fatalf("starts = %v, want found = %v", got, tc.wantFound)
			}
		})
	}
	t.Run("procexec may import them but may not start a shell", func(t *testing.T) {
		got := startsIn(t, map[string]string{"internal/procexec/x.go": "package p\n\nimport \"os/exec\"\n\nfunc f() { _ = exec.Command(\"sh\") }\n"})
		if len(got) != 1 {
			t.Fatalf("starts = %v, want the one call of sh", got)
		}
	})
	t.Run("teststub is exempt from the call rules too", func(t *testing.T) {
		got := startsIn(t, map[string]string{"internal/teststub/x.go": "package p\n\nimport \"os/exec\"\n\nfunc f() { _ = exec.Command(\"sh\", \"-c\") }\n"})
		if len(got) != 0 {
			t.Fatalf("starts = %v, want none", got)
		}
	})
	t.Run("a test file may import them", func(t *testing.T) {
		got := startsIn(t, map[string]string{"internal/other/x_test.go": execImporter, "internal/other/y.go": cleanSource})
		if len(got) != 0 {
			t.Fatalf("starts = %v, want none: only non-test files are held to the import rule", got)
		}
	})
}

func TestNoShellIsStartedAnywhereInTheModule(t *testing.T) {
	files, err := parseModule(moduleRoot(t), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 30 {
		t.Fatalf("parsed %d non-test files, want at least 30: the scan is not reading the module", len(files))
	}
	if !slices.ContainsFunc(files, func(f parsedFile) bool {
		return f.Path == "internal/procexec/exec.go" || strings.HasPrefix(f.Path, "internal/procexec/")
	}) {
		t.Fatal("internal/procexec was not scanned")
	}
	for _, s := range findShellStarts(files) {
		t.Errorf("a shell may be started: %v", s)
	}
}
