package bundle

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/v2-labs/orender-dispatch/internal/rib"
)

// located is a statement and the file that holds it.
type located struct {
	rib.Statement
	File string
}

// plain returns the statements of one file as located statements.
func plain(file string, statements []rib.Statement) []located {
	out := make([]located, len(statements))
	for i, st := range statements {
		out[i] = located{Statement: st, File: file}
	}
	return out
}

// archiveSource finds the archive that a ReadArchive statement of the file including names and
// returns its identity (the path the walk guards cycles with) and its statements. ok is false
// for an archive that cannot be found or read: its statement stays as it is.
type archiveSource func(including, name string) (file string, statements []rib.Statement, ok bool)

// expandArchives returns the statements of a scene RIB as orender executes them: each
// ReadArchive that source resolves is replaced, in place, by the statements of its archive,
// which are expanded the same way. An archive that is being expanded is not entered again, so a
// cycle ends; a statement keeps the file and line that hold it. A Procedural
// "DelayedReadArchive" is not expanded: orender reads it at render time.
func expandArchives(file string, statements []rib.Statement, source archiveSource) ([]located, error) {
	return expandArchivesLimit(file, statements, source, maxExpandedStatements)
}

// maxExpandedStatements bounds the statements one scene RIB expands to. Archives that read each
// other several times over would otherwise grow without bound.
const maxExpandedStatements = 10_000_000

// expandArchivesLimit is expandArchives with its own bound.
func expandArchivesLimit(file string, statements []rib.Statement, source archiveSource, limit int) ([]located, error) {
	var out []located
	err := expandInto(&out, file, statements, source, map[string]bool{file: true}, limit)
	return out, err
}

func expandInto(out *[]located, file string, statements []rib.Statement, source archiveSource, active map[string]bool, limit int) error {
	for _, st := range statements {
		if st.Name == "ReadArchive" {
			if args := stringArguments(st); len(args) > 0 {
				if inner, innerStatements, ok := source(file, args[0].Text); ok {
					if !active[inner] {
						active[inner] = true
						err := expandInto(out, inner, innerStatements, source, active, limit)
						delete(active, inner)
						if err != nil {
							return err
						}
					}
					continue
				}
			}
		}
		if len(*out) >= limit {
			return &SceneRuleError{Rule: RuleArchiveExpansion, Message: fmt.Sprintf(
				"%s:%d: the archives expand to more than %d statements, the limit of one scene", file, st.Line, limit)}
		}
		*out = append(*out, located{Statement: st, File: file})
	}
	return nil
}

// sceneReader reads the RIB files of a scene before collect copies them, each once. mainDir is
// the directory of the collect's first scene file.
type sceneReader struct {
	cache       map[string][]rib.Statement
	mainDir     string
	sharedRoots []string
	limit       int // the most statements one scene may expand to
}

func newSceneReader(mainDir string, sharedRoots []string) *sceneReader {
	return &sceneReader{cache: map[string][]rib.Statement{}, mainDir: mainDir, sharedRoots: sharedRoots, limit: maxExpandedStatements}
}

// read returns the statements of a RIB file.
func (s *sceneReader) read(file string) ([]rib.Statement, error) {
	if statements, ok := s.cache[file]; ok {
		return statements, nil
	}
	handle, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf("bundle: %w", err)
	}
	defer handle.Close()
	statements, err := rib.Scan(handle)
	if err != nil {
		return nil, fmt.Errorf("bundle: %s: %w", file, err)
	}
	s.cache[file] = statements
	return statements, nil
}

// source is the archiveSource of a scene that is not copied yet: the lookup of the scene's own
// statements answers it, as it answers collect's copy.
func (s *sceneReader) source(lk *lookup) archiveSource {
	return func(including, name string) (string, []rib.Statement, bool) {
		file, how := lk.find(including, name, kindArchive)
		if how != found {
			return "", nil, false // a file under a shared root is left alone, and not followed
		}
		statements, err := s.read(file)
		return file, statements, err == nil
	}
}

// expand returns the statements of the scene file with its archives expanded in place.
func (s *sceneReader) expand(file string) ([]located, error) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	statements, err := s.read(abs)
	if err != nil {
		return nil, err
	}
	return expandArchivesLimit(abs, statements, s.source(newLookup(s.mainDir, s.sharedRoots, statements)), s.limit)
}

// sourceError is a failure at a place in a source file. It is reported once, however deep the
// archives that led to it are nested.
type sourceError struct {
	File    string
	Line    int
	Message string
}

func (e *sourceError) Error() string {
	if e.Line == 0 {
		return e.File + ": " + e.Message
	}
	return fmt.Sprintf("%s:%d: %s", e.File, e.Line, e.Message)
}
