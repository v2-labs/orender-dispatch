package main

import (
	"fmt"
	"go/ast"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// listener is one place where a file listens on a network port or could.
type listener struct {
	Path string
	Line int
	Why  string
}

func (l listener) String() string { return fmt.Sprintf("%s:%d: %s", l.Path, l.Line, l.Why) }

// findListeners reports where a file of the module could listen on a network port (FR-043,
// FR-052): an import of net, of net/http or of a package below net/http, and a call of Listen,
// ListenAndServe, ListenPacket or Serve, on any receiver. It is meant to run over every file of
// the module, test files included.
func findListeners(files []parsedFile) []listener {
	var found []listener
	for _, f := range files {
		for _, spec := range f.AST.Imports {
			value, err := strconv.Unquote(spec.Path.Value)
			if err == nil && isNetworkPackage(value) {
				found = append(found, listener{f.Path, f.Fset.Position(spec.Pos()).Line, "imports " + value})
			}
		}
		ast.Inspect(f.AST, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && slices.Contains(listenCalls, sel.Sel.Name) {
					found = append(found, listener{f.Path, f.Fset.Position(call.Pos()).Line, "calls " + sel.Sel.Name})
				}
			}
			return true
		})
	}
	return found
}

// listenCalls are the names of the calls that listen or serve.
var listenCalls = []string{"Listen", "ListenAndServe", "ListenPacket", "Serve"}

// isNetworkPackage reports whether the import path is net, net/http or a package below net/http.
func isNetworkPackage(importPath string) bool {
	return importPath == "net" || importPath == "net/http" || strings.HasPrefix(importPath, "net/http/")
}

// listenersIn parses the synthetic files (module-relative path to source) and scans them.
func listenersIn(t *testing.T, files map[string]string) []listener {
	t.Helper()
	parsed, err := parseModule(writeModule(t, files), true)
	if err != nil {
		t.Fatalf("parseModule: %v", err)
	}
	return findListeners(parsed)
}

func TestFindListenersOnSyntheticSource(t *testing.T) {
	// The synthetic sources are string literals, so a scan of this file finds nothing in them.
	tests := []struct {
		name   string
		source string
		want   int
	}{
		{"an import of net", "package p\n\nimport \"net\"\n\nvar _ net.Addr\n", 1},
		{"an import of net/http", "package p\n\nimport \"net/http\"\n\nvar _ http.Client\n", 1},
		{"an import of net/http/httptest", "package p\n\nimport \"net/http/httptest\"\n\nvar _ = httptest.NewRecorder\n", 1},
		{"an import of net under a name", "package p\n\nimport n \"net\"\n\nvar _ n.Addr\n", 1},
		{"an import of net/url is not a listener", "package p\n\nimport \"net/url\"\n\nvar _ url.URL\n", 0},
		{"an import of net/netip is not a listener", "package p\n\nimport \"net/netip\"\n\nvar _ netip.Addr\n", 0},
		{"an import of a path that only begins like net", "package p\n\nimport \"network\"\n\nvar _ network.X\n", 0},
		{"a call of net.Listen", "package p\n\nfunc f() { _, _ = net.Listen(\"tcp\", \":0\") }\n", 1},
		{"a call of ListenAndServe", "package p\n\nfunc f() { _ = http.ListenAndServe(\":0\", nil) }\n", 1},
		{"a call of ListenPacket", "package p\n\nfunc f() { _, _ = net.ListenPacket(\"udp\", \":0\") }\n", 1},
		{"a call of Serve on a server value", "package p\n\nfunc f(s server, l int) { _ = s.Serve(l) }\n", 1},
		{"a call of Listen on a config value", "package p\n\nfunc f(c config) { _, _ = c.Listen(nil, \"tcp\", \":0\") }\n", 1},
		{"an import and a call count one each", "package p\n\nimport \"net\"\n\nfunc f() { _, _ = net.Listen(\"tcp\", \":0\") }\n", 2},
		{"a function that is only named like one", "package p\n\nfunc Serve() {}\n\nfunc g() { listen := 1; _ = listen }\n", 0},
		{"a clean file", "package p\n\nimport \"fmt\"\n\nfunc f() { fmt.Println(\"hello\") }\n", 0},
	}
	if len(tests) == 0 {
		t.Fatal("the table is empty")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			const place = "internal/other/x.go"
			got := listenersIn(t, map[string]string{place: tc.source})
			if len(got) != tc.want {
				t.Fatalf("listeners = %v, want %d", got, tc.want)
			}
			for _, l := range got {
				if l.Path != place || l.Line == 0 || l.Why == "" {
					t.Errorf("a listener without its place and reason: %+v", l)
				}
			}
		})
	}
	t.Run("a test file is scanned too", func(t *testing.T) {
		got := listenersIn(t, map[string]string{"internal/other/x_test.go": "package p\n\nimport \"net\"\n\nvar _ net.Addr\n"})
		if len(got) != 1 {
			t.Fatalf("listeners = %v, want the one import", got)
		}
	})
	t.Run("a file under testdata is not part of the module", func(t *testing.T) {
		parsed, err := parseModule(writeModule(t, map[string]string{
			"internal/other/testdata/x.go": "package p\n\nimport \"net\"\n\nvar _ net.Addr\n",
			"internal/other/y.go":          "package p\n",
		}), true)
		if err != nil {
			t.Fatal(err)
		}
		if got := findListeners(parsed); len(got) != 0 {
			t.Fatalf("listeners = %v, want none", got)
		}
	})
}

func TestNothingInTheModuleListens(t *testing.T) {
	files, err := parseModule(moduleRoot(t), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 30 {
		t.Fatalf("parsed %d files, want at least 30: the scan is not reading the module", len(files))
	}
	tests := 0
	for _, f := range files {
		if strings.HasSuffix(f.Path, "_test.go") {
			tests++
		}
	}
	if tests == 0 {
		t.Fatal("no test file was parsed: the scan must cover test files too")
	}
	if !slices.ContainsFunc(files, func(f parsedFile) bool { return f.Path == "cmd/orender-dispatch/nolisten_test.go" }) {
		t.Fatal("this file was not scanned")
	}
	for _, l := range findListeners(files) {
		t.Errorf("a file may listen on a network port: %v", l)
	}
}
