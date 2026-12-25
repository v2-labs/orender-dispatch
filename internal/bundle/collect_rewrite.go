package bundle

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/rib"
)

// stringDeclaration matches the inline declaration of a string parameter: "string name", with
// an optional storage class and an optional array length.
var stringDeclaration = regexp.MustCompile(`^(?:(?:constant|uniform|varying|vertex|facevarying|facevertex) +)?string(?:\[[0-9]+\])? +[^ ]+$`)

// stringType matches the type of a Declare statement that declares a string.
var stringType = regexp.MustCompile(`^(?:(?:constant|uniform|varying|vertex|facevarying|facevertex) +)?string(?:\[[0-9]+\])?$`)

// searchDir maps a kind of an Option "searchpath" that names files the bundle holds to the
// directory that holds them, and says whether the kind is one of them. The launcher's generated
// search paths reach these directories.
func searchDir(kind string) (dir string, known bool) {
	switch kind {
	case "shader":
		return ShadersDir, true
	case "texture":
		return TexturesDir, true
	case "archive":
		return SceneDir, true
	}
	return "", false
}

// assets copies the files a scene refers to into a bundle under construction and rewrites the
// references inside the RIB files it copies (contracts/bundle-format.md, "Collect"). It never
// holds a file in memory except a RIB, which the scanner reads whole.
type assets struct {
	root        string
	sharedRoots []string
	owner       map[string]string // bundle path -> the source that claimed it
	declared    map[string]bool   // names a Declare statement made string parameters
	mainDir     string            // the directory of the collect's first scene file; "" for the file's own
}

// newAssets starts an asset set for the bundle root, which must exist. An absolute path under
// one of sharedRoots is left as written, neither copied nor rewritten.
func newAssets(root string, sharedRoots []string) *assets {
	return &assets{root: root, sharedRoots: sharedRoots, owner: map[string]string{}, declared: map[string]bool{}}
}

// claim records that the file src is to become the bundle path dst. It reports false when src
// already holds dst, and fails when another source does.
func (a *assets) claim(dst, src string) (bool, error) {
	previous, taken := a.owner[dst]
	switch {
	case !taken:
		a.owner[dst] = src
		return true, nil
	case previous == src:
		return false, nil
	}
	return false, fmt.Errorf("bundle: two files would become %s: %s and %s", dst, previous, src)
}

// target is the file system path of a bundle path.
func (a *assets) target(dst string) string {
	return filepath.Join(a.root, filepath.FromSlash(dst))
}

// addFile copies the file src to the bundle path dst unchanged.
func (a *assets) addFile(src, dst string) error {
	abs, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	claimed, err := a.claim(dst, abs)
	if err != nil || !claimed {
		return err
	}
	return a.copyTo(abs, dst)
}

// copyTo streams the file src to the bundle path dst.
func (a *assets) copyTo(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("bundle: %w", err)
	}
	defer in.Close()
	out, err := a.create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return fmt.Errorf("bundle: copying %s to %s: %w", src, dst, err)
	}
	return out.Close()
}

// create makes the file of a bundle path and its directories.
func (a *assets) create(dst string) (*os.File, error) {
	target := a.target(dst)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return nil, fmt.Errorf("bundle: %w", err)
	}
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, fmt.Errorf("bundle: %w", err)
	}
	return out, nil
}

// addRIB copies the RIB file src to the bundle path dst, rewriting its absolute references and
// following the archives it reads. A RIB with nothing to rewrite is copied byte for byte, and a
// gzip RIB that is rewritten is written back compressed.
func (a *assets) addRIB(src, dst string) error {
	abs, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	return a.addRIBWith(abs, dst, nil)
}

// sceneLookup reads the scene file's own statements to make the lookup its references use. A
// file that cannot be read gives a lookup with no search path: the rewrite reports the error.
func (a *assets) sceneLookup(abs string) *lookup {
	mainDir := a.mainDir
	if mainDir == "" {
		mainDir = filepath.Dir(abs)
	}
	var statements []rib.Statement
	if in, err := os.Open(abs); err == nil {
		statements, _ = rib.Scan(in)
		in.Close()
	}
	return newLookup(mainDir, a.sharedRoots, statements)
}

// addRIBWith is addRIB for the absolute file abs, with the lookup of the scene it belongs to
// (nil: the file is itself a scene file and makes its own).
func (a *assets) addRIBWith(abs, dst string, lk *lookup) error {
	claimed, err := a.claim(dst, abs)
	if err != nil || !claimed {
		return err
	}
	in, err := os.Open(abs)
	if err != nil {
		return fmt.Errorf("bundle: %w", err)
	}
	defer in.Close()
	out, err := a.create(dst)
	if err != nil {
		return err
	}
	if lk == nil {
		lk = a.sceneLookup(abs)
	}
	rewriter := &ribRewriter{assets: a, lookup: lk, file: abs, cachedStart: -1}
	changes, err := rib.Rewrite(in, out, rewriter.replace)
	switch {
	case rewriter.err != nil:
		err = rewriter.err // it knows its file and line already, and so does any archive below
	case err != nil:
		err = &sourceError{File: abs, Message: err.Error()}
	case len(changes) == 0:
		if restoreErr := restoreBytes(in, out); restoreErr != nil {
			err = &sourceError{File: abs, Message: restoreErr.Error()}
		}
	}
	if closeErr := out.Close(); err == nil && closeErr != nil {
		err = &sourceError{File: abs, Message: closeErr.Error()}
	}
	return err
}

// restoreBytes replaces the contents of out with those of in, byte for byte.
func restoreBytes(in, out *os.File) error {
	if err := out.Truncate(0); err != nil {
		return err
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err := io.Copy(out, in)
	return err
}

// ribRewriter decides, for one RIB file, which string tokens are replaced. A failure is kept in
// err because the rewriter's callback cannot return one.
type ribRewriter struct {
	assets *assets
	lookup *lookup
	file   string // the absolute path of the RIB being rewritten
	err    error

	cachedStart  int // the offset of the first token of the statement whose values are cached
	cachedValues map[int]string
}

func (r *ribRewriter) fail(line int, format string, args ...any) (string, bool) {
	if r.err == nil {
		r.err = &sourceError{File: r.file, Line: line, Message: fmt.Sprintf(format, args...)}
	}
	return "", false
}

// replace is the rib.Func of a rewrite.
func (r *ribRewriter) replace(st rib.Statement, tok rib.Token) (string, bool) {
	if r.err != nil {
		return "", false
	}
	switch st.Name {
	case "ReadArchive":
		if name, ok := archiveNameToken(st); ok && name.Start == tok.Start {
			return r.archive(st, tok)
		}
		return "", false
	case "Declare":
		r.declare(st)
		return "", false
	case "Procedural":
		// A DelayedReadArchive names an archive like ReadArchive does; the strings of any other
		// procedural are a program, a module and their arguments.
		if name, ok := archiveNameToken(st); ok && name.Start == tok.Start {
			return r.archive(st, tok)
		}
		return "", false
	case "Option":
		if args := stringArguments(st); len(args) > 0 && args[0].Text == "searchpath" {
			return r.searchPath(st, tok)
		}
	}
	if _, isValue := r.values(st)[tok.Start]; isValue {
		return r.parameter(tok)
	}
	return "", false
}

// declare notes a Declare statement: from here on the name is a string parameter, or not.
func (r *ribRewriter) declare(st rib.Statement) {
	if args := stringArguments(st); len(args) >= 2 {
		if stringType.MatchString(args[1].Text) {
			r.assets.declared[args[0].Text] = true
		} else {
			delete(r.assets.declared, args[0].Text)
		}
	}
}

// values returns the string values of the statement's parameter list, keyed by the token's start
// offset, each with the name of the parameter it belongs to. A parameter is a name string at
// the top level, after the statement's first string (which is never a parameter name: it is the
// request's own name argument), followed by its values:
//   - a bracketed array, whose strings are all values, whether or not the name was declared;
//   - or a single string, which is a value only when the name is a string parameter: declared
//     inline ("string name") or by a Declare statement. In an Option "searchpath" the name is
//     a kind and the value is always one.
func (r *ribRewriter) values(st rib.Statement) map[int]string {
	tokens := st.Tokens
	if len(tokens) == 0 {
		return nil
	}
	if r.cachedStart == tokens[0].Start && r.cachedValues != nil {
		return r.cachedValues
	}
	args := stringArguments(st)
	searchpath := st.Name == "Option" && len(args) > 0 && args[0].Text == "searchpath"
	values := map[int]string{}
	depth, first := 0, true
	for i := 0; i < len(tokens); i++ {
		switch tokens[i].Kind {
		case rib.OpenBracket:
			depth++
			continue
		case rib.CloseBracket:
			depth = max(depth-1, 0)
			continue
		case rib.String:
		default:
			continue
		}
		if depth > 0 {
			continue
		}
		if first {
			first = false
			continue
		}
		if i+1 >= len(tokens) {
			break
		}
		name := tokens[i].Text
		switch next := tokens[i+1]; next.Kind {
		case rib.String:
			if searchpath || stringDeclaration.MatchString(name) || r.assets.declared[name] {
				values[next.Start] = name
				i++
			}
		case rib.OpenBracket:
			j := i + 2
			for ; j < len(tokens) && tokens[j].Kind != rib.CloseBracket; j++ {
				if tokens[j].Kind == rib.String {
					values[tokens[j].Start] = name
				}
			}
			i = j
		}
	}
	r.cachedStart, r.cachedValues = tokens[0].Start, values
	return values
}

// underSharedRoot reports whether an absolute path lies under a shared root.
func (r *ribRewriter) underSharedRoot(p string) bool {
	return underRoots(r.assets.sharedRoots, p)
}

// underRoots reports whether p is one of roots or lies under one, component by component.
func underRoots(roots []string, p string) bool {
	cleaned := path.Clean(p)
	for _, root := range roots {
		root = path.Clean(root)
		if cleaned == root || strings.HasPrefix(cleaned, strings.TrimSuffix(root, "/")+"/") {
			return true
		}
	}
	return false
}

// regularFile reports whether p is a file, after following links.
func regularFile(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.Mode().IsRegular()
}

// hasDotDot reports whether a slash-separated path has a ".." component.
func hasDotDot(p string) bool {
	return slices.Contains(strings.Split(p, "/"), "..")
}

// archive handles the name of a ReadArchive or a DelayedReadArchive. An absolute name is copied
// to scene/ and rewritten to the copy's path. A relative name is looked for by the lookup (D2),
// copied to scene/ under the same name, and rewritten to the copy's path when it holds a
// directory (D1); a bare name stays as written, because the launcher's search path reaches
// scene/.
func (r *ribRewriter) archive(st rib.Statement, tok rib.Token) (string, bool) {
	name, label := tok.Text, st.Name
	if label == "Procedural" {
		label = "DelayedReadArchive"
	}
	if strings.HasPrefix(name, "/") {
		if r.underSharedRoot(name) {
			return "", false
		}
		src, how := r.lookup.find(r.file, name, kindArchive)
		if how != found {
			return r.fail(tok.Line, "%s %q: the file does not exist", label, name)
		}
		dst := path.Join(SceneDir, filepath.Base(name))
		if err := r.assets.addRIBWith(src, dst, r.lookup); err != nil {
			r.err = err
			return "", false
		}
		return dst, true
	}
	if name == "" || hasDotDot(name) || pathProblem(name) != "" {
		return r.fail(tok.Line, "%s %q: a relative archive name must not be empty or hold a \"..\" component", label, name)
	}
	src, how := r.lookup.find(r.file, name, kindArchive)
	if how == shared {
		return "", false
	}
	if how != found {
		return r.fail(tok.Line, "%s %q: not found in the main scene's directory, beside the including file or in the scene's archive search path (looked for %s)", label, name, src)
	}
	dst := path.Join(SceneDir, name)
	if err := r.assets.addRIBWith(src, dst, r.lookup); err != nil {
		r.err = err
		return "", false
	}
	return dst, strings.Contains(name, "/")
}

// searchPath rewrites each absolute element of an Option "searchpath" value of a kind the bundle
// holds to the directory that holds that kind. Other elements stay as written: "&", "@", ".",
// "%VAR%" and relative ones.
func (r *ribRewriter) searchPath(st rib.Statement, tok rib.Token) (string, bool) {
	declaration, isValue := r.values(st)[tok.Start]
	if !isValue {
		return "", false
	}
	dir, known := searchDir(declaration[strings.LastIndexByte(declaration, ' ')+1:])
	if !known {
		return "", false
	}
	elements := strings.Split(tok.Text, ":")
	changed := false
	for i, element := range elements {
		if strings.HasPrefix(element, "/") && !r.underSharedRoot(element) {
			elements[i], changed = dir, true
		}
	}
	return strings.Join(elements, ":"), changed
}

// parameter handles a value of a string parameter. An absolute path to an existing file is
// copied to textures/ and rewritten to the copy's path. A relative path to an existing file, found
// by the lookup (D2), is copied to textures/ under the same name, and rewritten to the copy's path
// when it holds a directory (D1). A value that names no file is left alone: it is a name, not a
// reference.
func (r *ribRewriter) parameter(tok rib.Token) (string, bool) {
	value := tok.Text
	if value == "" {
		return "", false
	}
	if strings.HasPrefix(value, "/") {
		if r.underSharedRoot(value) || !regularFile(value) {
			return "", false
		}
		dst := path.Join(TexturesDir, filepath.Base(value))
		if err := r.assets.addFile(value, dst); err != nil {
			r.err = err
			return "", false
		}
		return dst, true
	}
	src, how := r.lookup.find(r.file, value, kindTexture)
	if how != found {
		return "", false // no file, or one under a shared root: left as written
	}
	if hasDotDot(value) || pathProblem(value) != "" {
		return r.fail(tok.Line, "%q names a file outside the including file's directory: make the reference absolute or move the file", value)
	}
	dst := path.Join(TexturesDir, value)
	if err := r.assets.addFile(src, dst); err != nil {
		r.err = err
		return "", false
	}
	return dst, strings.Contains(value, "/")
}
