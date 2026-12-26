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
// `-ldflags -X`, and the //go:embed variable of the progress package. `version` is matched by its
// exact file and name; the embedded variable by its directory and its //go:embed directive.
const (
	versionFile = "cmd/orender-dispatch/main.go"
	versionName = "version"
	embedDir    = "internal/progress"
)

// findPackageVars reports the package-level variables of the files that Constitution III and plan
// A-5 do not allow: any variable that is not a sentinel error (errors.New), a compiled regular
// expression (regexp.MustCompile), a blank interface assertion (var _ I = T{}), `version` in
// cmd/orender-dispatch/main.go, or a variable of a file of internal/progress that carries a
// //go:embed directive in its doc comment (the shared helper parses with comments). A variable inside a function is not package-level and is never reported.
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
					if why := notAllowedVar(f, gen, vs, i); why != "" {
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
func notAllowedVar(f parsedFile, gen *ast.GenDecl, vs *ast.ValueSpec, i int) string {
	name := vs.Names[i].Name
	switch {
	case name == "_" && vs.Type != nil:
		return "" // var _ I = T{}: a check at compile time that holds no value
	case f.Path == versionFile && name == versionName:
		return ""
	case path.Dir(f.Path) == embedDir && hasEmbedDirective(gen, vs):
		return ""
	case len(vs.Values) == len(vs.Names) && isCallOf(f, vs.Values[i], "errors", "New"):
		return ""
	case len(vs.Values) == len(vs.Names) && isCallOf(f, vs.Values[i], "regexp", "MustCompile"):
		return ""
	}
	return "only a sentinel error, a compiled regular expression, a blank interface assertion, version in " +
		versionFile + " or the embedded schema in " + embedDir + " may be package-level: make a lookup table a function or a switch"
}

// hasEmbedDirective reports whether a //go:embed directive with at least one pattern is in the
// doc comment of the declaration: the spec's own, or the statement's when it declares one
// variable with no parentheses.
func hasEmbedDirective(gen *ast.GenDecl, vs *ast.ValueSpec) bool {
	docs := []*ast.CommentGroup{vs.Doc}
	if !gen.Lparen.IsValid() {
		docs = append(docs, gen.Doc)
	}
	for _, doc := range docs {
		if doc == nil {
			continue
		}
		for _, c := range doc.List {
			// The directive is "//go:embed" and a space or tab, then the patterns.
			if rest, ok := strings.CutPrefix(c.Text, "//go:embed"); ok && (strings.HasPrefix(rest, " ") || strings.HasPrefix(rest, "\t")) && len(strings.Fields(rest)) > 0 {
				return true
			}
		}
	}
	return false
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

// The embedded schema is recognised by its //go:embed directive, which only a scan that keeps
// comments can see, not by its name or by an import of embed (T176).
func TestThePackageVarScanReadsTheGoEmbedDirective(t *testing.T) {
	const progress = "internal/progress/schema.go"
	const head = "package p\n\nimport _ \"embed\"\n\n"
	tests := []struct {
		name      string
		path      string
		source    string
		wantNames []string // the names reported
	}{
		{"a directive", progress, head + "//go:embed schema/x.json\nvar schema []byte\n", nil},
		{"a directive and another name", progress, head + "//go:embed schema/x.json\nvar blob string\n", nil},
		{"a directive with several patterns", progress, head + "//go:embed a.json b.json\nvar schema []byte\n", nil},
		{"a directive in a block", progress, head + "var (\n\t//go:embed a.json\n\tschema []byte\n)\n", nil},
		{"a directive after other comment lines", progress, head + "// The schema.\n//go:embed a.json\nvar schema []byte\n", nil},
		{"embed imported and no directive", progress, head + "var schema []byte\n", []string{"schema"}},
		{"embed imported and a comment only", progress, head + "// the schema, embedded\nvar schema []byte\n", []string{"schema"}},
		{"a comment that is not a directive", progress, head + "// go:embed a.json\nvar schema []byte\n", []string{"schema"}},
		{"a directive with no pattern", progress, head + "//go:embed\nvar schema []byte\n", []string{"schema"}},
		{"a directive of another name", progress, head + "//go:generate x\nvar schema []byte\n", []string{"schema"}},
		{"the directive of another variable", progress, head + "//go:embed a.json\nvar schema []byte\n\nvar second []byte\n", []string{"second"}},
		{"a directive outside internal/progress", "internal/other/schema.go", head + "//go:embed a.json\nvar schema []byte\n", []string{"schema"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var names []string
			for _, v := range varsIn(t, map[string]string{tc.path: tc.source}) {
				names = append(names, v.Name)
			}
			if !slices.Equal(names, tc.wantNames) {
				t.Fatalf("reported %v, want %v", names, tc.wantNames)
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
