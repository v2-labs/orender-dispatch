package bundle

import (
	"path/filepath"
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/rib"
)

// The kinds of file a name can ask for, as the kinds of an Option "searchpath" call them.
const (
	kindArchive = "archive"
	kindTexture = "texture"
)

// archiveNameToken returns the token that names an archive in a ReadArchive statement, or in a
// Procedural "DelayedReadArchive" ["name"] [bound] one.
func archiveNameToken(st rib.Statement) (rib.Token, bool) {
	args := stringArguments(st)
	switch {
	case st.Name == "ReadArchive" && len(args) > 0:
		return args[0], true
	case st.Name == "Procedural" && len(args) > 0 && args[0].Text == "DelayedReadArchive":
		depth := 0
		for _, token := range st.Tokens {
			switch token.Kind {
			case rib.OpenBracket:
				depth++
			case rib.CloseBracket:
				depth = max(depth-1, 0)
			case rib.String:
				if depth == 1 {
					return token, true
				}
			}
		}
	}
	return rib.Token{}, false
}

// lookup is where collect looks for the file a relative name refers to. It is the one place
// both the copy and the scene's outputs ask (D2 of plan.md A-8). The order is:
//  1. the directory of the main scene file, where orender would run;
//  2. the directory of the file that holds the reference;
//  3. for a bare name only (no "/"), each absolute element of the scene's own
//     Option "searchpath" of the matching kind, in the order the scene sets them.
//
// The first regular file wins. An absolute name is the file itself.
type lookup struct {
	mainDir     string
	sharedRoots []string
	paths       map[string][]string // kind -> absolute search path elements, in order
}

// newLookup reads the Option "searchpath" statements of the scene's own statements.
func newLookup(mainDir string, sharedRoots []string, statements []rib.Statement) *lookup {
	return &lookup{mainDir: mainDir, sharedRoots: sharedRoots, paths: searchPaths(statements)}
}

// searchPaths gathers the absolute elements of each Option "searchpath" kind.
func searchPaths(statements []rib.Statement) map[string][]string {
	paths := map[string][]string{}
	for _, st := range statements {
		args := stringArguments(st)
		if st.Name != "Option" || len(args) == 0 || args[0].Text != "searchpath" {
			continue
		}
		tokens := st.Tokens
		for i := 0; i < len(tokens); i++ {
			if tokens[i].Kind != rib.String || tokens[i].Start == args[0].Start || i+1 >= len(tokens) {
				continue
			}
			kind := tokens[i].Text[strings.LastIndexByte(tokens[i].Text, ' ')+1:]
			var values []rib.Token
			switch next := tokens[i+1]; next.Kind {
			case rib.String:
				values, i = []rib.Token{next}, i+1
			case rib.OpenBracket:
				j := i + 2
				for ; j < len(tokens) && tokens[j].Kind != rib.CloseBracket; j++ {
					if tokens[j].Kind == rib.String {
						values = append(values, tokens[j])
					}
				}
				i = j
			}
			for _, value := range values {
				for _, element := range strings.Split(value.Text, ":") {
					if strings.HasPrefix(element, "/") {
						paths[kind] = append(paths[kind], element)
					}
				}
			}
		}
	}
	return paths
}

// foundIn says how a lookup ended.
type foundIn int

const (
	notFound foundIn = iota // no file: the path returned is the place beside the including file
	found                   // a regular file at the path returned
	shared                  // a file in a search path element under a shared root: leave the name alone
)

// find returns the file the name refers to and how the lookup ended. It stops at the first
// match. A match in a search path element under a shared root ends it with shared: the name is
// left as written and nothing is copied, because the render host reaches the element as written.
// Without a match it returns the place beside the including file, for the error message.
func (l *lookup) find(including, name, kind string) (string, foundIn) {
	if strings.HasPrefix(name, "/") {
		if regularFile(name) {
			return filepath.Clean(name), found
		}
		return filepath.Clean(name), notFound
	}
	beside := filepath.Join(filepath.Dir(including), filepath.FromSlash(name))
	var candidates []string
	if l.mainDir != "" {
		candidates = append(candidates, filepath.Join(l.mainDir, filepath.FromSlash(name)))
	}
	candidates = append(candidates, beside)
	for _, candidate := range candidates {
		if regularFile(candidate) {
			return candidate, found
		}
	}
	if !strings.Contains(name, "/") {
		for _, element := range l.paths[kind] {
			if candidate := filepath.Join(element, name); regularFile(candidate) {
				if underRoots(l.sharedRoots, element) {
					return candidate, shared
				}
				return candidate, found
			}
		}
	}
	return beside, notFound
}
