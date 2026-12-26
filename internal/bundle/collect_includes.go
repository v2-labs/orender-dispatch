package bundle

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// includePattern matches an #include line of a shader: a quoted or an angle-bracket name.
var includePattern = regexp.MustCompile(`^[ \t]*#[ \t]*include[ \t]*(?:"([^"\n]+)"|<([^>\n]+)>)`)

// includeLine is an #include line of a shader source or header.
type includeLine struct {
	Name string
	Line int
}

// scanIncludes lists the #include lines of a source, in order. It reads lines that start with
// the directive, so an include inside a comment that starts earlier on its line is not seen.
func scanIncludes(source []byte) []includeLine {
	var found []includeLine
	for i, line := range strings.Split(string(source), "\n") {
		match := includePattern.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		name := match[1]
		if name == "" {
			name = match[2]
		}
		found = append(found, includeLine{Name: name, Line: i + 1})
	}
	return found
}

// addShader copies the shader source src to shaders/<its base name> and follows its #include
// lines recursively. A header is looked for as oshader -I does it: in the including file's own
// directory, then in each of includeDirs in the order given. The SHADERS_INCLUDE environment
// variable is not read. A header is copied to shaders/<the include text>, so that the include
// still resolves through the launcher's -I shaders. It returns the bundle paths of the headers,
// sorted. A header nothing resolves, and two headers for one bundle path, are errors.
func (a *assets) addShader(src string, includeDirs []string) ([]string, error) {
	abs, err := filepath.Abs(src)
	if err != nil {
		return nil, err
	}
	dirs := make([]string, len(includeDirs))
	for i, dir := range includeDirs {
		if dirs[i], err = filepath.Abs(dir); err != nil {
			return nil, err
		}
	}
	dst := path.Join(ShadersDir, filepath.Base(abs))
	claimed, err := a.claim(dst, abs)
	if err != nil {
		return nil, err
	}
	if claimed {
		if err := a.copyTo(abs, dst); err != nil {
			return nil, err
		}
	}
	walk := &includeWalk{assets: a, dirs: dirs, visited: map[string]bool{abs: true}, headers: map[string]bool{}}
	if err := walk.follow(abs); err != nil {
		return nil, err
	}
	headers := make([]string, 0, len(walk.headers))
	for header := range walk.headers {
		headers = append(headers, header)
	}
	slices.Sort(headers)
	return headers, nil
}

// includeWalk is the state of the include search of one shader.
type includeWalk struct {
	assets  *assets
	dirs    []string
	visited map[string]bool // the source files already followed, which ends a cycle
	headers map[string]bool // the bundle paths of the headers copied
}

func (w *includeWalk) follow(file string) error {
	source, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf("bundle: %w", err)
	}
	for _, include := range scanIncludes(source) {
		header, dst, err := w.resolve(file, include)
		if err != nil {
			return err
		}
		claimed, err := w.assets.claim(dst, header)
		if err != nil {
			return fmt.Errorf("bundle: %s:%d: #include %q: %w", file, include.Line, include.Name, err)
		}
		if claimed {
			if err := w.assets.copyTo(header, dst); err != nil {
				return err
			}
		}
		w.headers[dst] = true
		if w.visited[header] {
			continue
		}
		w.visited[header] = true
		if err := w.follow(header); err != nil {
			return err
		}
	}
	return nil
}

// resolve finds the file an include names and the bundle path it is copied to.
func (w *includeWalk) resolve(file string, include includeLine) (src, dst string, err error) {
	name := include.Name
	where := fmt.Sprintf("bundle: %s:%d: #include %q", file, include.Line, name)
	if strings.HasPrefix(name, "/") {
		return "", "", fmt.Errorf("%s: an absolute include cannot be bundled", where)
	}
	if hasDotDot(name) || pathProblem(name) != "" {
		return "", "", fmt.Errorf("%s: the name must be a relative path with no .. component, no colon and no control character", where)
	}
	searched := append([]string{filepath.Dir(file)}, w.dirs...)
	for _, dir := range searched {
		candidate := filepath.Join(dir, filepath.FromSlash(name))
		if regularFile(candidate) {
			return candidate, path.Join(ShadersDir, name), nil
		}
	}
	return "", "", fmt.Errorf("%s: not found in %s", where, strings.Join(searched, ", "))
}
