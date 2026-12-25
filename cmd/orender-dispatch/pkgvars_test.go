package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"path"
	"slices"
	"strings"
	"testing"
)

// packageVar is one package-level variable that the module may not declare.
type packageVar struct {
	Path string
	Line int
	Name string
	Why  string
}

func (v packageVar) String() string {
	return fmt.Sprintf("%s:%d: package-level variable %s: %s", v.Path, v.Line, v.Name, v.Why)
}

// The two build-time constants of plan A-5: `version` in the command's main.go, the target of
// `-ldflags -X`, and the //go:embed variable of the progress package. Each is matched by its exact
// file or directory.
const (
	versionFile = "cmd/orender-dispatch/main.go"
	versionName = "version"
	embedDir    = "internal/progress"
	embedName   = "schema"
)

// findPackageVars reports the package-level variables of the files that Constitution III and plan
// A-5 do not allow: any variable that is not a sentinel error (errors.New), a compiled regular
// expression (regexp.MustCompile), a blank interface assertion (var _ I = T{}), `version` in
// cmd/orender-dispatch/main.go, or `schema` in a file of internal/progress that imports embed
// (the //go:embed variable; the shared helper keeps no comments, so the directive itself is not
// read). A variable inside a function is not package-level and is never reported.
func findPackageVars(files []parsedFile) []packageVar {
	var found []packageVar
	for _, f := range files {
		for _, decl := range f.AST.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range vs.Names {
					if why := notAllowedVar(f, vs, i); why != "" {
						found = append(found, packageVar{f.Path, f.Fset.Position(name.Pos()).Line, name.Name, why})
					}
				}
			}
		}
	}
	return found
}

// notAllowedVar says why the i-th name of a package-level declaration is not one of the allowed
// forms, or "" when it is.
func notAllowedVar(f parsedFile, vs *ast.ValueSpec, i int) string {
	name := vs.Names[i].Name
	switch {
	case name == "_" && vs.Type != nil:
		return "" // var _ I = T{}: a check at compile time that holds no value
	case f.Path == versionFile && name == versionName:
		return ""
	case path.Dir(f.Path) == embedDir && name == embedName && slices.Contains(f.Imports, "embed"):
		return ""
	case len(vs.Values) == len(vs.Names) && isCallOf(f, vs.Values[i], "errors", "New"):
		return ""
	case len(vs.Values) == len(vs.Names) && isCallOf(f, vs.Values[i], "regexp", "MustCompile"):
		return ""
	}
	return "only a sentinel error, a compiled regular expression, a blank interface assertion, version in " +
		versionFile + " or the embedded schema in " + embedDir + " may be package-level: make a lookup table a function or a switch"
}

// isCallOf reports whether e is a call of pkg.fn, where pkg is the standard library package of
// that name as the file imports it.
func isCallOf(f parsedFile, e ast.Expr, pkg, fn string) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != fn {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	return ok && x.Name != "" && x.Name == localName(f, pkg)
}

// varsIn parses the synthetic files (module-relative path to source) and scans them.
func varsIn(t *testing.T, files map[string]string) []packageVar {
	t.Helper()
	root := writeModule(t, files)
	parsed, err := parseModule(root, true)
	if err != nil {
		t.Fatalf("parseModule: %v", err)
	}
	return findPackageVars(parsed)
}

func TestFindPackageVarsOnSyntheticSource(t *testing.T) {
	const where = "internal/other/x.go"
	tests := []struct {
		name   string
		source string
		want   []string // the names reported
	}{
		{"a map", "package p\n\nvar table = map[string]bool{\"a\": true}\n", []string{"table"}},
		{"a slice", "package p\n\nvar names = []string{\"a\"}\n", []string{"names"}},
		{"a struct", "package p\n\ntype T struct{ A int }\n\nvar cfg = T{A: 1}\n", []string{"cfg"}},
		{"a declaration with no value", "package p\n\nvar counter int\n", []string{"counter"}},
		{"a function value", "package p\n\nvar hook = func() {}\n", []string{"hook"}},
		{"an error built another way", "package p\n\nimport \"fmt\"\n\nvar ErrX = fmt.Errorf(\"x\")\n", []string{"ErrX"}},
		{"a grouped block names only its members that are not allowed", "package p\n\nimport (\n\t\"errors\"\n\t\"regexp\"\n)\n\nvar (\n\tErrA = errors.New(\"a\")\n\tre = regexp.MustCompile(`x`)\n\tbad = []int{1}\n)\n", []string{"bad"}},
		{"a sentinel error", "package p\n\nimport \"errors\"\n\nvar ErrX = errors.New(\"x\")\n", nil},
		{"a compiled regular expression", "package p\n\nimport \"regexp\"\n\nvar re = regexp.MustCompile(`^a$`)\n", nil},
		{"a blank interface assertion", "package p\n\ntype I interface{}\ntype T struct{}\n\nvar _ I = T{}\n", nil},
		{"a blank assertion of a pointer", "package p\n\ntype I interface{}\ntype T struct{}\n\nvar _ I = (*T)(nil)\n", nil},
		{"a variable in a function", "package p\n\nfunc f() int {\n\tvar local = map[string]int{}\n\treturn len(local)\n}\n", nil},
		{"a constant", "package p\n\nconst c = 1\n", nil},
		{"errors.New of a package that is not errors", "package p\n\nimport errors \"example.test/errors\"\n\nvar ErrX = errors.New(\"x\")\n", []string{"ErrX"}},
		{"an error and a table in one declaration", "package p\n\nimport \"errors\"\n\nvar ErrX, table = errors.New(\"x\"), map[string]int{}\n", []string{"table"}},
		{"a blank name with no interface type", "package p\n\nvar _ = map[string]int{}\n", []string{"_"}},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := varsIn(t, map[string]string{where: tc.source})
			var names []string
			for _, v := range got {
				names = append(names, v.Name)
				if v.Path != where || v.Line == 0 || v.Why == "" {
					t.Errorf("a variable without its place and reason: %+v", v)
				}
			}
			if !slices.Equal(names, tc.want) {
				t.Fatalf("reported %v, want %v", names, tc.want)
			}
		})
	}
}

func TestThePackageVarScanAllowsOnlyTheTwoBuildTimeConstantsOfA5(t *testing.T) {
	const embedded = "package p\n\nimport _ \"embed\"\n\n//go:embed schema/x.json\nvar schema []byte\n"
	const versionVar = "package main\n\nvar version = \"dev\"\n"
	tests := []struct {
		path      string
		source    string
		wantFound bool
	}{
		{"cmd/orender-dispatch/main.go", versionVar, false},
		{"cmd/orender-dispatch/other.go", versionVar, true},
		{"internal/cli/main.go", versionVar, true},
		{"cmd/orender-dispatch/main.go", "package main\n\nvar other = \"dev\"\n", true},
		{"internal/progress/schema.go", embedded, false},
		{"internal/progress/sub/schema.go", embedded, true},
		{"internal/progressx/schema.go", embedded, true},
		{"internal/other/schema.go", embedded, true},
		{"internal/progress/schema.go", "package p\n\nvar schema []byte\n", true},
		{"internal/progress/schema.go", "package p\n\nimport _ \"embed\"\n\n//go:embed a.json\nvar schema []byte\n\nvar second = []byte(\"x\")\n", true},
	}
	for _, tc := range tests {
		t.Run(tc.path+" "+strings.Fields(tc.source)[len(strings.Fields(tc.source))-1], func(t *testing.T) {
			got := varsIn(t, map[string]string{tc.path: tc.source})
			if (len(got) > 0) != tc.wantFound {
				t.Fatalf("found %v, want found = %v", got, tc.wantFound)
			}
		})
	}
}

func TestNoPackageLevelVariableOutsideTheAllowedKindsAnywhereInTheModule(t *testing.T) {
	files, err := parseModule(moduleRoot(t), false)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 30 {
		t.Fatalf("parsed %d non-test files, want at least 30: the scan is not reading the module", len(files))
	}
	for _, v := range findPackageVars(files) {
		t.Errorf("Constitution III and plan A-5 allow no such variable: %v", v)
	}
}
