package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// writeModule writes files (slash-separated names) under a new directory and returns it.
func writeModule(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func pathsOf(files []parsedFile) []string {
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
	}
	slices.Sort(out)
	return out
}

func findFile(t *testing.T, files []parsedFile, path string) parsedFile {
	t.Helper()
	for _, f := range files {
		if f.Path == path {
			return f
		}
	}
	t.Fatalf("%s was not parsed; parsed %v", path, pathsOf(files))
	return parsedFile{}
}

const sampleSource = `package a

import (
	"fmt"
	run "os/exec"
)

func f(ctx int, name string) {
	fmt.Println("hi")
	run.Command("sh", "-c", name)
	run.CommandContext(nil, "bash", name, 3)
	other.Command("x")
}
`

func sampleModule() map[string]string {
	return map[string]string{
		"go.mod":              "module example.test/m\n\ngo 1.25\n",
		"a.go":                sampleSource,
		"a_test.go":           "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n",
		"sub/b.go":            "package sub\n\nfunc B() {}\n",
		"sub/deeper/c.go":     "package deeper\n",
		"testdata/skipped.go": "package skipped\n\nthis is not even Go\n",
		".hidden/d.go":        "package hidden\n\nthis is not even Go\n",
		"_ignored/e.go":       "package ignored\n\nthis is not even Go\n",
		"notes.txt":           "not Go",
	}
}

func TestParseModuleListsTheGoFilesOfTheModule(t *testing.T) {
	root := writeModule(t, sampleModule())
	files, err := parseModule(root, false)
	if err != nil {
		t.Fatalf("parseModule: %v", err)
	}
	if want := []string{"a.go", "sub/b.go", "sub/deeper/c.go"}; !slices.Equal(pathsOf(files), want) {
		t.Fatalf("files = %v, want %v (test files, testdata, and the directories that begin with . or _ are left out)", pathsOf(files), want)
	}
	a := findFile(t, files, "a.go")
	if want := []string{"fmt", "os/exec"}; !slices.Equal(a.Imports, want) {
		t.Errorf("imports = %v, want %v", a.Imports, want)
	}
	if a.AST == nil || a.AST.Name.Name != "a" || a.Fset == nil {
		t.Errorf("the file is not parsed: %+v", a)
	}
}

func TestParseModuleIncludesTestFilesOnRequest(t *testing.T) {
	root := writeModule(t, sampleModule())
	files, err := parseModule(root, true)
	if err != nil {
		t.Fatalf("parseModule: %v", err)
	}
	if want := []string{"a.go", "a_test.go", "sub/b.go", "sub/deeper/c.go"}; !slices.Equal(pathsOf(files), want) {
		t.Fatalf("files = %v, want %v", pathsOf(files), want)
	}
	if got := findFile(t, files, "a_test.go").Imports; !slices.Equal(got, []string{"testing"}) {
		t.Errorf("imports of the test file = %v", got)
	}
}

func TestParseModuleErrors(t *testing.T) {
	t.Run("a root with no Go file is an error, so a scan that read nothing cannot pass", func(t *testing.T) {
		root := writeModule(t, map[string]string{"go.mod": "module m\n", "README.md": "none", "testdata/x.go": "package x\n"})
		if files, err := parseModule(root, true); err == nil {
			t.Fatalf("parsed %v of a tree with no Go file, want an error", pathsOf(files))
		}
	})
	t.Run("a root with only test files is an error without them", func(t *testing.T) {
		root := writeModule(t, map[string]string{"x_test.go": "package x\n"})
		if _, err := parseModule(root, false); err == nil {
			t.Fatal("no error when every file is a test file and tests are left out")
		}
		if files, err := parseModule(root, true); err != nil || len(files) != 1 {
			t.Fatalf("with tests: %v, %v", pathsOf(files), err)
		}
	})
	t.Run("a file that does not parse is an error", func(t *testing.T) {
		root := writeModule(t, map[string]string{"bad.go": "package x\n\nfunc (\n"})
		if _, err := parseModule(root, false); err == nil {
			t.Fatal("no error for a file with a syntax error")
		}
	})
	t.Run("a root that does not exist is an error", func(t *testing.T) {
		if _, err := parseModule(filepath.Join(t.TempDir(), "absent"), false); err == nil {
			t.Fatal("no error for a missing root")
		}
	})
}

func TestCallsOfFindsTheCallsOfAPackageFunction(t *testing.T) {
	root := writeModule(t, sampleModule())
	files, err := parseModule(root, false)
	if err != nil {
		t.Fatal(err)
	}
	a := findFile(t, files, "a.go")
	// os/exec is imported as run, and the helper follows the name the file gave it.
	commands := callsOf(a, "os/exec", "Command")
	if len(commands) != 1 {
		t.Fatalf("Command calls = %+v, want 1", commands)
	}
	if want := []string{"sh", "-c", ""}; !slices.Equal(commands[0].Args, want) || commands[0].Line != 10 {
		t.Errorf("call = %+v, want args %q at line 10 (a variable is the empty string)", commands[0], want)
	}
	contexts := callsOf(a, "os/exec", "CommandContext")
	if len(contexts) != 1 || !slices.Equal(contexts[0].Args, []string{"", "bash", "", ""}) {
		t.Errorf("CommandContext calls = %+v, want one with args [\"\" \"bash\" \"\" \"\"] (nil, a variable and a number are not string literals)", contexts)
	}
	if got := callsOf(a, "fmt", "Println"); len(got) != 1 || !slices.Equal(got[0].Args, []string{"hi"}) {
		t.Errorf("Println calls = %+v", got)
	}
	if got := callsOf(a, "os/exec", "Run"); len(got) != 0 {
		t.Errorf("a function never called is found: %+v", got)
	}
	if got := callsOf(a, "os", "Command"); len(got) != 0 {
		t.Errorf("a package the file does not import is found: %+v", got)
	}
	if got := callsOf(findFile(t, files, "sub/b.go"), "os/exec", "Command"); len(got) != 0 {
		t.Errorf("a file with no call has one: %+v", got)
	}
}
