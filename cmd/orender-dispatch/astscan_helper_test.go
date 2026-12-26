package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// The shared AST helper of the module's source scans (no shell, no listener, no git). It is the
// one place that walks the module's files; a scan adds a rule over what it returns, never a
// walker of its own. Files are parsed with their comments, so a scan can read a directive such as
// //go:embed.

// parsedFile is one parsed Go file of the module.
type parsedFile struct {
	// Path is the file's path relative to the module root, slash-separated.
	Path string
	// Imports are the import paths of the file, in source order.
	Imports []string
	// AST and Fset are the parsed file and the file set its positions belong to.
	AST  *ast.File
	Fset *token.FileSet
}

// callSite is one call found by callsOf.
type callSite struct {
	Line int
	// Args are the call's arguments: the value of a string literal, and "" for any other.
	Args []string
}

// parseModule parses every Go file under root: test files only when includeTests is true. A
// directory named testdata, or one whose name begins with "." or "_", is skipped, as the go tool
// skips it. A root that holds no Go file is an error, so a scan that read nothing cannot pass.
func parseModule(root string, includeTests bool) ([]parsedFile, error) {
	var files []parsedFile
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p != root && (name == "testdata" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || (!includeTests && strings.HasSuffix(name, "_test.go")) {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		fset := token.NewFileSet()
		parsed, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			return fmt.Errorf("parsing %s: %w", filepath.ToSlash(rel), err)
		}
		file := parsedFile{Path: filepath.ToSlash(rel), AST: parsed, Fset: fset}
		for _, spec := range parsed.Imports {
			if value, err := strconv.Unquote(spec.Path.Value); err == nil {
				file.Imports = append(file.Imports, value)
			}
		}
		files = append(files, file)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no Go file under %s: a scan of nothing proves nothing", root)
	}
	return files, nil
}

// localName is the name the file gives the package at importPath, or "" if it does not import
// it (or imports it as _ or .).
func localName(f parsedFile, importPath string) string {
	for _, spec := range f.AST.Imports {
		if value, err := strconv.Unquote(spec.Path.Value); err != nil || value != importPath {
			continue
		}
		switch {
		case spec.Name == nil:
			return path.Base(importPath)
		case spec.Name.Name == "_" || spec.Name.Name == ".":
			return ""
		default:
			return spec.Name.Name
		}
	}
	return ""
}

// callsOf returns the calls of pkg.fn in f, where pkg is an import path ("os/exec") and the
// call is written with the name the file gives that package. Each call has its arguments: the
// value of a string literal, and "" for any other expression.
func callsOf(f parsedFile, pkg, fn string) []callSite {
	name := localName(f, pkg)
	if name == "" {
		return nil
	}
	var calls []callSite
	ast.Inspect(f.AST, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != fn {
			return true
		}
		if x, ok := sel.X.(*ast.Ident); !ok || x.Name != name {
			return true
		}
		site := callSite{Line: f.Fset.Position(call.Pos()).Line}
		for _, arg := range call.Args {
			site.Args = append(site.Args, stringLiteral(arg))
		}
		calls = append(calls, site)
		return true
	})
	return calls
}

// stringLiteral is the value of a string literal, and "" for any other expression.
func stringLiteral(e ast.Expr) string {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return ""
	}
	value, err := strconv.Unquote(lit.Value)
	if err != nil {
		return ""
	}
	return value
}
