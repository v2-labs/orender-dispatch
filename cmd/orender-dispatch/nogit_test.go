package main

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"testing"
)

// gitCall is one place where a file starts git.
type gitCall struct {
	Path string
	Line int
	Why  string
}

func (g gitCall) String() string { return fmt.Sprintf("%s:%d: %s", g.Path, g.Line, g.Why) }

// gitName is the program the scan looks for. It is built from parts so that this file does not
// contain the word on its own.
var gitName = "gi" + "t"

// findGitCalls reports where a file of the module starts git (FR-052): a call of exec.Command or
// exec.CommandContext whose program, as a string literal, has the base name git (so git,
// /usr/bin/git and ./git, and not gitk or digit). It runs over test and non-test files alike. A
// program that is not a literal is not seen: no code of the module builds a program name.
func findGitCalls(files []parsedFile) []gitCall {
	var found []gitCall
	for _, f := range files {
		for _, call := range []struct {
			fn      string
			program int // the index of the program among the arguments
		}{{"Command", 0}, {"CommandContext", 1}} {
			for _, site := range callsOf(f, "os/exec", call.fn) {
				if call.program < len(site.Args) && path.Base(site.Args[call.program]) == gitName {
					found = append(found, gitCall{f.Path, site.Line, "exec." + call.fn + " starts " + gitName})
				}
			}
		}
	}
	return found
}

// gitCallsIn parses the synthetic files (module-relative path to source) and scans them.
func gitCallsIn(t *testing.T, files map[string]string) []gitCall {
	t.Helper()
	parsed, err := parseModule(writeModule(t, files), true)
	if err != nil {
		t.Fatalf("parseModule: %v", err)
	}
	return findGitCalls(parsed)
}

func TestFindGitCallsOnSyntheticSource(t *testing.T) {
	// The synthetic programs are written with the name built from parts, and the whole source is
	// a string, so a scan of this file finds nothing in them.
	src := func(call, program string) string {
		return "package p\n\nimport \"os/exec\"\n\nfunc f() { _ = exec." + call + "(" + program + ") }\n"
	}
	quoted := func(name string) string { return `"` + name + `"` }
	tests := []struct {
		name   string
		source string
		want   int
	}{
		{"exec.Command of the program", src("Command", quoted(gitName)+`, "status"`), 1},
		{"exec.Command of a path to the program", src("Command", quoted("/usr/bin/"+gitName)), 1},
		{"exec.Command of a relative path to the program", src("Command", quoted("./"+gitName)), 1},
		{"exec.CommandContext of the program", src("CommandContext", "nil, "+quoted(gitName)), 1},
		{"a program named like a longer word", src("Command", quoted(gitName+"k")), 0},
		{"a program that only ends in the name", src("Command", quoted("digi"+gitName)), 0},
		{"the name as an argument of another program", src("Command", `"tool", `+quoted(gitName)), 0},
		{"another program", src("Command", `"go", "build"`), 0},
		{"a clean file", "package p\n\nfunc f() {}\n", 0},
	}
	if len(tests) == 0 {
		t.Fatal("the table is empty")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			const place = "internal/other/x.go"
			got := gitCallsIn(t, map[string]string{place: tc.source})
			if len(got) != tc.want {
				t.Fatalf("calls = %v, want %d", got, tc.want)
			}
			for _, g := range got {
				if g.Path != place || g.Line == 0 || g.Why == "" {
					t.Errorf("a call without its place and reason: %+v", g)
				}
			}
		})
	}
	t.Run("a test file is scanned too", func(t *testing.T) {
		got := gitCallsIn(t, map[string]string{"internal/other/x_test.go": src("Command", quoted(gitName))})
		if len(got) != 1 {
			t.Fatalf("calls = %v, want the one call", got)
		}
	})
	t.Run("a call through a renamed import is seen", func(t *testing.T) {
		source := "package p\n\nimport run \"os/exec\"\n\nfunc f() { _ = run.Command(" + quoted(gitName) + ") }\n"
		if got := gitCallsIn(t, map[string]string{"internal/other/x.go": source}); len(got) != 1 {
			t.Fatalf("calls = %v, want the one call", got)
		}
	})
	t.Run("a Command of another package is not exec", func(t *testing.T) {
		source := "package p\n\nimport \"example.com/other\"\n\nfunc f() { _ = other.Command(" + quoted(gitName) + ") }\n"
		if got := gitCallsIn(t, map[string]string{"internal/other/x.go": source}); len(got) != 0 {
			t.Fatalf("calls = %v, want none", got)
		}
	})
}

func TestNothingInTheModuleCallsGit(t *testing.T) {
	files, err := parseModule(moduleRoot(t), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 30 {
		t.Fatalf("parsed %d files, want at least 30: the scan is not reading the module", len(files))
	}
	tests, calls := 0, 0
	for _, f := range files {
		if strings.HasSuffix(f.Path, "_test.go") {
			tests++
		}
		calls += len(callsOf(f, "os/exec", "Command")) + len(callsOf(f, "os/exec", "CommandContext"))
	}
	if tests == 0 {
		t.Fatal("no test file was parsed: the scan must cover test files too")
	}
	if calls == 0 {
		t.Fatal("the scan saw no exec.Command at all, though the module's tests start processes: it is not looking")
	}
	if !slices.ContainsFunc(files, func(f parsedFile) bool { return f.Path == "cmd/orender-dispatch/nogit_test.go" }) {
		t.Fatal("this file was not scanned")
	}
	for _, g := range findGitCalls(files) {
		t.Errorf("a file may start git: %v", g)
	}
}
