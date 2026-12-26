package bundle

import (
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/openrender"
	"github.com/v2-labs/orender-dispatch/internal/rib"
)

// DisplayUse is one Display statement of the scene: its type and where it is. The standard
// types are decided against an install, which run only has once it has located one (A-2).
type DisplayUse struct {
	Type      string `json:"type"`
	File      string `json:"file"`
	Line      int    `json:"line"`
	Statement string `json:"statement"`
}

// flagSet is what the flag scans of a bundle found: the procedurals, the native code and the
// Display statements the display-type flags were decided from.
type flagSet struct {
	procedurals []ProceduralFlag
	native      []NativeFlag
	displays    []DisplayUse
}

// entryPaths lists the paths of file entries.
func entryPaths(entries []FileEntry) []string {
	paths := make([]string, len(entries))
	for i, entry := range entries {
		paths[i] = entry.Path
	}
	return paths
}

// flags recomputes the flags of the bundle from the RIB files the verifier has parsed and from
// the files at paths (every file outside the ignored directories). install may be nil.
func (v *verifier) flags(paths []string, install *openrender.Install) (flagSet, error) {
	ribs := v.parsedRIBs()
	native, err := nativeFileFlags(v.fsys, paths)
	if err != nil {
		return flagSet{}, err
	}
	displays := displayUses(ribs)
	native = append(native, DisplayNative(displays, install)...)
	sortNative(native)
	return flagSet{procedurals: proceduralFlags(ribs), native: native, displays: displays}, nil
}

// parsedRIBs returns the RIB files that parsed, sorted by path.
func (v *verifier) parsedRIBs() []*ribFile {
	var out []*ribFile
	for _, file := range v.ribs {
		if file != nil {
			out = append(out, file)
		}
	}
	slices.SortFunc(out, func(a, b *ribFile) int { return strings.Compare(a.path, b.path) })
	return out
}

// recomputeFlags is the flag scan of a bundle that is not being verified (collect before it
// writes the manifest, and show): it parses every RIB file under scene/ and follows its archives
// as verify does, and recomputes the flags from them and from the files at paths.
func recomputeFlags(fsys fs.FS, sharedRoots, paths []string, install *openrender.Install) (flagSet, error) {
	v := &verifier{fsys: fsys, manifest: Manifest{SharedRoots: sharedRoots}, present: map[string]bool{}, report: &Report{}, ribs: map[string]*ribFile{}, limit: maxExpandedStatements}
	for _, p := range paths {
		v.present[p] = true
	}
	for _, p := range paths {
		if strings.HasPrefix(p, SceneDir+"/") && isRIBName(p) {
			if _, err := v.parse(p); err != nil {
				return flagSet{}, err
			}
		}
	}
	return v.flags(paths, install)
}

// displayUses lists the Display statements of the RIB files, in file and line order.
func displayUses(ribs []*ribFile) []DisplayUse {
	var out []DisplayUse
	for _, file := range ribs {
		for _, st := range file.statements {
			if st.Name != "Display" {
				continue
			}
			args := stringArguments(st)
			if len(args) < 2 {
				continue
			}
			out = append(out, DisplayUse{Type: args[1].Text, File: file.path, Line: st.Line, Statement: statementText(st)})
		}
	}
	return out
}

// DisplayStatement is the text of a display-type flag's statement: the RIB file and line, then
// the statement.
func DisplayStatement(use DisplayUse) string {
	return fmt.Sprintf("%s:%d: %s", use.File, use.Line, use.Statement)
}

// DisplayTypeOf reads the Display type back out of a display-type flag. ok is false for a flag
// that is of another kind or whose statement does not read as a Display, such as one edited by
// hand: the caller then treats the type as unknown.
func DisplayTypeOf(flag NativeFlag) (string, bool) {
	if flag.Kind != KindDisplayType {
		return "", false
	}
	_, text, found := strings.Cut(flag.Statement, ": ")
	if !found {
		return "", false
	}
	statements, err := rib.Scan(strings.NewReader(text))
	if err != nil || len(statements) != 1 || statements[0].Name != "Display" {
		return "", false
	}
	args := stringArguments(statements[0])
	if len(args) < 2 {
		return "", false
	}
	return args[1].Text, true
}

func sortNative(flags []NativeFlag) {
	slices.SortStableFunc(flags, func(a, b NativeFlag) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if c := strings.Compare(a.Kind, b.Kind); c != 0 {
			return c
		}
		return strings.Compare(a.Statement, b.Statement)
	})
}

func proceduralKey(f ProceduralFlag) string {
	return fmt.Sprintf("%s at %s:%d", f.Kind, f.File, f.Line)
}

func nativeKey(f NativeFlag) string {
	if f.Statement == "" {
		return f.Kind + " " + f.Path
	}
	return f.Kind + " " + f.Path + " (" + f.Statement + ")"
}

// MergeProcedurals returns the union of the lists, each use once (by kind, file and line), in
// file and line order. Run refuses on the union of the manifest's flags and the recomputed ones.
func MergeProcedurals(lists ...[]ProceduralFlag) []ProceduralFlag {
	seen := map[string]bool{}
	out := []ProceduralFlag{}
	for _, list := range lists {
		for _, flag := range list {
			if key := proceduralKey(flag); !seen[key] {
				seen[key] = true
				out = append(out, flag)
			}
		}
	}
	slices.SortStableFunc(out, func(a, b ProceduralFlag) int {
		if c := strings.Compare(a.File, b.File); c != 0 {
			return c
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return strings.Compare(a.Kind, b.Kind)
	})
	return out
}

// MergeNative returns the union of the lists, each flag once, in path order.
func MergeNative(lists ...[]NativeFlag) []NativeFlag {
	seen := map[string]bool{}
	out := []NativeFlag{}
	for _, list := range lists {
		for _, flag := range list {
			if key := nativeKey(flag); !seen[key] {
				seen[key] = true
				out = append(out, flag)
			}
		}
	}
	sortNative(out)
	return out
}

// divergenceNotes compares the manifest's flag lists with the recomputed ones. A list that
// differs gives one note of the rule flags-divergence, naming what the manifest lacks and what
// the files no longer justify.
func divergenceNotes(m Manifest, found flagSet) []Violation {
	var notes []Violation
	add := func(list string, listed, recomputed []string) {
		lacks, extra := difference(listed, recomputed)
		if len(lacks) == 0 && len(extra) == 0 {
			return
		}
		var parts []string
		if len(lacks) > 0 {
			parts = append(parts, "the manifest lacks "+strings.Join(lacks, "; "))
		}
		if len(extra) > 0 {
			parts = append(parts, "the manifest lists what the scene and the files no longer hold: "+strings.Join(extra, "; "))
		}
		notes = append(notes, Violation{Rule: RuleFlagsDivergence, File: ManifestFile,
			Message: fmt.Sprintf("the %s of the manifest differ from the recomputed ones: %s (run refuses on both)", list, strings.Join(parts, "; "))})
	}
	add("procedurals", mapKeys(m.Procedurals, proceduralKey), mapKeys(found.procedurals, proceduralKey))
	add("native flags", mapKeys(m.Native, nativeKey), mapKeys(found.native, nativeKey))
	return notes
}

func mapKeys[T any](list []T, key func(T) string) []string {
	out := make([]string, len(list))
	for i, item := range list {
		out[i] = key(item)
	}
	return out
}

// difference returns what recomputed has that listed lacks, and the reverse, each sorted.
func difference(listed, recomputed []string) (lacks, extra []string) {
	have := map[string]bool{}
	for _, key := range listed {
		have[key] = true
	}
	want := map[string]bool{}
	for _, key := range recomputed {
		want[key] = true
		if !have[key] {
			lacks = append(lacks, key)
		}
	}
	for key := range maps.Keys(have) {
		if !want[key] {
			extra = append(extra, key)
		}
	}
	slices.Sort(lacks)
	slices.Sort(extra)
	return slices.Compact(lacks), extra
}
