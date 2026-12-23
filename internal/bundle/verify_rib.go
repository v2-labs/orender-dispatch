package bundle

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/framerange"
	"github.com/v2-labs/orender-dispatch/internal/jobmodel"
	"github.com/v2-labs/orender-dispatch/internal/openrender"
	"github.com/v2-labs/orender-dispatch/internal/rib"
)

// maxArchiveNameLength is the first length of an archive name that the rule archive-name-length
// refuses: names of 256 bytes or more.
const maxArchiveNameLength = 256

// makeStatements are the statements that bake a file at render time, which a bundle must not
// hold (P-11): the pre-steps bake them.
var makeStatements = map[string]bool{
	"MakeTexture":             true,
	"MakeShadow":              true,
	"MakeLatLongEnvironment":  true,
	"MakeCubeFaceEnvironment": true,
	"MakeBrickMap":            true,
}

// windowsDrive matches a path that starts with a drive letter.
var windowsDrive = regexp.MustCompile(`^[A-Za-z]:[\\/]`)

// ribFile is one RIB file of the bundle, read once.
type ribFile struct {
	path       string
	statements []rib.Statement
}

// verifier is one pass of the rules that read the RIB, the template and the parameter values.
type verifier struct {
	fsys     fs.FS
	manifest Manifest
	present  map[string]bool
	report   *Report
	ribs     map[string]*ribFile
	limit    int // the most statements a scene RIB may expand to
}

// checkContents runs the rules that read file contents and adds what they find to report. It
// ends by recomputing the flags and comparing them with the manifest's.
func checkContents(fsys fs.FS, manifest Manifest, actual []FileEntry, report *Report, limit int, install *openrender.Install) error {
	v := &verifier{fsys: fsys, manifest: manifest, present: map[string]bool{}, report: report, ribs: map[string]*ribFile{}, limit: limit}
	for _, entry := range actual {
		v.present[entry.Path] = true
		if problem := pathProblem(entry.Path); problem != "" {
			v.violate(Violation{Rule: RulePathCharacter, File: entry.Path, Message: problem})
		}
	}
	if err := v.jsonFile(TemplateFile, true); err != nil {
		return err
	}
	if err := v.jsonFile(ParameterValuesFile, false); err != nil {
		return err
	}
	if err := v.scene(actual); err != nil {
		return err
	}
	found, err := v.flags(entryPaths(actual), install)
	if err != nil {
		return err
	}
	report.Procedurals, report.Native, report.Displays = found.procedurals, found.native, found.displays
	report.Notes = append(report.Notes, divergenceNotes(manifest, found)...)
	return nil
}

func (v *verifier) violate(violation Violation) {
	v.report.RuleViolations = append(v.report.RuleViolations, violation)
}

// absolute records an absolute path unless it lies under a shared root.
func (v *verifier) absolute(file string, line int, statement, p string) {
	if v.underSharedRoot(p) {
		return
	}
	v.report.AbsolutePaths = append(v.report.AbsolutePaths, AbsolutePath{File: file, Line: line, Statement: statement, Path: p})
}

// underSharedRoot reports whether p is a shared root or lies under one, component by component.
func (v *verifier) underSharedRoot(p string) bool {
	return underRoots(v.manifest.SharedRoots, p)
}

// isAbsolute reports whether a string is an absolute path: it starts with a slash or a drive.
func isAbsolute(s string) bool {
	return strings.HasPrefix(s, "/") || windowsDrive.MatchString(s)
}

// jsonFile reads template.json or parameter_values.json, if it is there, looking for absolute
// paths; for the template it also runs the job-model validator.
func (v *verifier) jsonFile(name string, isTemplate bool) error {
	if !v.present[name] {
		return nil
	}
	data, err := fs.ReadFile(v.fsys, name)
	if err != nil {
		return fmt.Errorf("bundle: reading %s: %w", name, err)
	}
	for _, s := range jsonStrings(data) {
		if isAbsolute(s.value) {
			v.absolute(name, s.line, s.path, s.value)
		}
	}
	if isTemplate {
		v.template(data)
	}
	return nil
}

// template runs the job model's decoder and validator.
func (v *verifier) template(data []byte) {
	job, err := jobmodel.Decode(data)
	if err != nil {
		v.report.TemplateErrors = append(v.report.TemplateErrors, jobmodel.DecodeViolation(err))
		return
	}
	v.report.TemplateErrors = append(v.report.TemplateErrors, jobmodel.Violations(jobmodel.Validate(job))...)
}

// jsonString is a string value of a JSON document with where it is.
type jsonString struct {
	path  string
	line  int
	value string
}

// jsonStrings lists every string value of a JSON document, with its JSON path and line. Object
// keys are not values. A document that does not parse yields the strings read before the error.
func jsonStrings(data []byte) []jsonString {
	type level struct {
		object  bool
		key     string
		index   int
		wantKey bool
	}
	var (
		stack []level
		out   []jsonString
	)
	pathOf := func() string {
		var b strings.Builder
		for _, l := range stack {
			if l.object {
				b.WriteString("." + l.key)
			} else {
				b.WriteString("[" + strconv.Itoa(l.index) + "]")
			}
		}
		return strings.TrimPrefix(b.String(), ".")
	}
	valueDone := func() {
		if n := len(stack); n > 0 && stack[n-1].object {
			stack[n-1].wantKey = true
		}
	}
	valueStarts := func() {
		if n := len(stack); n > 0 && !stack[n-1].object {
			stack[n-1].index++
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	for {
		token, err := decoder.Token()
		if err != nil {
			return out
		}
		offset := int(decoder.InputOffset())
		switch t := token.(type) {
		case json.Delim:
			switch t {
			case '{', '[':
				valueStarts()
				stack = append(stack, level{object: t == '{', wantKey: t == '{', index: -1})
			default:
				stack = stack[:len(stack)-1]
				valueDone()
			}
		case string:
			if n := len(stack); n > 0 && stack[n-1].object && stack[n-1].wantKey {
				stack[n-1].key, stack[n-1].wantKey = t, false
				continue
			}
			valueStarts()
			out = append(out, jsonString{path: pathOf(), line: 1 + bytes.Count(data[:min(offset, len(data))], []byte("\n")), value: t})
			valueDone()
		default:
			valueStarts()
			valueDone()
		}
	}
}

// scene checks the scene RIB files, the archives they read and the outputs they name.
func (v *verifier) scene(actual []FileEntry) error {
	frames, err := framerange.Parse(v.manifest.Frames)
	if err != nil {
		return nil // Validate refused the manifest already
	}
	outputs := map[int][]string{}
	switch v.manifest.Scene.Layout {
	case LayoutPerFrame:
		for _, frame := range frames {
			file := v.perFramePath(frame)
			if !v.present[file] {
				v.violate(Violation{Rule: RuleFramesMismatch, File: file, Message: fmt.Sprintf("frame %d has no RIB: %s is not in the bundle", frame, file)})
				continue
			}
			parsed, err := v.parse(file)
			if err != nil {
				return err
			}
			if parsed == nil {
				continue
			}
			expanded, err := v.expand(parsed)
			if err != nil {
				v.violate(expansionViolation(file, err))
				continue
			}
			found, findings := displayOutputs(expanded, LayoutPerFrame, []int{frame})
			v.displayFindings(file, findings)
			outputs[frame] = found[frame]
		}
	case LayoutSequence:
		file := v.manifest.Scene.File
		if v.present[file] {
			parsed, err := v.parse(file)
			if err != nil {
				return err
			}
			if parsed != nil {
				v.sequence(parsed, frames, outputs)
			}
		}
	}
	for _, entry := range actual {
		if strings.HasPrefix(entry.Path, SceneDir+"/") && isRIBName(entry.Path) {
			if _, err := v.parse(entry.Path); err != nil {
				return err
			}
		}
	}
	v.collisions(frames, outputs)
	return nil
}

func isRIBName(name string) bool {
	return strings.HasSuffix(name, ".rib") || strings.HasSuffix(name, ".rib.gz")
}

// sequence checks the one RIB of a sequence scene.
func (v *verifier) sequence(parsed *ribFile, frames []int, outputs map[int][]string) {
	expanded, err := v.expand(parsed)
	if err != nil {
		v.violate(expansionViolation(parsed.path, err))
		return
	}
	blocks := frameNumbers(expanded)
	if len(blocks) == 0 {
		v.violate(Violation{Rule: RuleSequenceWithoutFrameBegin, File: parsed.path,
			Message: "the scene has no FrameBegin, so it cannot be split into one task for each frame"})
	} else {
		for _, frame := range frames {
			if !slices.Contains(blocks, frame) {
				v.violate(Violation{Rule: RuleFramesMismatch, File: parsed.path, Message: fmt.Sprintf("frame %d has no FrameBegin block in %s", frame, parsed.path)})
			}
		}
	}
	found, findings := displayOutputs(expanded, LayoutSequence, frames)
	v.displayFindings(parsed.path, findings)
	for frame, names := range found {
		outputs[frame] = names
	}
}

// perFramePath is the path of the RIB of one frame: the pattern with its run of # replaced by
// the frame number, zero-padded to the run's width.
func (v *verifier) perFramePath(frame int) string {
	pattern := v.manifest.Scene.Pattern
	run := hashRun(pattern)
	return strings.Replace(pattern, run, fmt.Sprintf("%0*d", len(run), frame), 1)
}

func (v *verifier) displayFindings(file string, findings []displayFinding) {
	for _, f := range findings {
		where := file
		if f.File != "" {
			where = f.File
		}
		v.violate(Violation{Rule: f.Rule, File: where, Line: f.Line, Statement: f.Statement, Message: f.Message})
	}
}

// collisions reports the output files that two or more frames name. A frame that has no Display
// is reported by no-display and is left out here.
func (v *verifier) collisions(frames []int, outputs map[int][]string) {
	owners := map[string][]int{}
	for _, frame := range frames {
		for _, name := range slices.Compact(slices.Sorted(slices.Values(outputs[frame]))) {
			if name != noDisplayOutput {
				owners[name] = append(owners[name], frame)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(owners)) {
		if len(owners[name]) < 2 {
			continue
		}
		list := make([]string, len(owners[name]))
		for i, frame := range owners[name] {
			list[i] = strconv.Itoa(frame)
		}
		v.violate(Violation{Rule: RuleOutputCollision, Message: fmt.Sprintf("%s is the output of frames %s", name, strings.Join(list, ", "))})
	}
}

// parse reads one RIB file once, checks its statements and follows its archives. It returns
// nil, with the violation recorded, for a file that does not parse.
func (v *verifier) parse(file string) (*ribFile, error) {
	if parsed, seen := v.ribs[file]; seen {
		return parsed, nil
	}
	v.ribs[file] = nil
	handle, err := v.fsys.Open(file)
	if err != nil {
		return nil, fmt.Errorf("bundle: opening %s: %w", file, err)
	}
	defer handle.Close()
	statements, err := rib.Scan(handle)
	if err != nil {
		rule := RuleRIBSyntax
		if errors.Is(err, rib.ErrBinary) {
			rule = RuleBinaryRIB
		}
		v.violate(Violation{Rule: rule, File: file, Message: err.Error()})
		return nil, nil
	}
	parsed := &ribFile{path: file, statements: statements}
	v.ribs[file] = parsed
	for _, st := range statements {
		if err := v.statement(file, st); err != nil {
			return nil, err
		}
	}
	return parsed, nil
}

// statement applies the per-statement rules to one statement of a RIB file.
func (v *verifier) statement(file string, st rib.Statement) error {
	text := statementText(st)
	if makeStatements[st.Name] {
		v.violate(Violation{Rule: RuleMakeStatement, File: file, Line: st.Line, Statement: text,
			Message: st.Name + " bakes a file at render time: the pre-steps bake textures, so the bundle must not hold it"})
	}
	var archive string
	if name, ok := archiveNameToken(st); ok {
		archive = name.Text
		v.archiveName(file, st, text, archive)
	}
	v.absolutes(file, st, text)
	if archive != "" {
		if candidate, found := v.findArchive(archive); found {
			if _, err := v.parse(candidate); err != nil {
				return err
			}
		}
	}
	return nil
}

// findArchive is where verify looks for the archive an archive names: scene/ first, then the
// bundle root. An absolute name or one with an unusable character is nowhere (the rules report
// it). Statement following and the outputs of the scene both use it.
func (v *verifier) findArchive(name string) (string, bool) {
	if name == "" || isAbsolute(name) || pathProblem(name) != "" {
		return "", false
	}
	for _, candidate := range []string{path.Join(SceneDir, name), name} {
		if v.present[candidate] && isRIBName(candidate) {
			return candidate, true
		}
	}
	return "", false
}

// archiveSource is the archiveSource of a bundle whose RIB files were read already.
func (v *verifier) archiveSource(_, name string) (string, []rib.Statement, bool) {
	file, found := v.findArchive(name)
	if !found {
		return "", nil, false
	}
	parsed := v.ribs[file]
	if parsed == nil {
		return "", nil, false
	}
	return file, parsed.statements, true
}

// expansionViolation turns the error of an expansion into the rule that reports it.
func expansionViolation(file string, err error) Violation {
	message := err.Error()
	var rule *SceneRuleError
	if errors.As(err, &rule) {
		message = rule.Message
	}
	return Violation{Rule: RuleArchiveExpansion, File: file, Message: message}
}

// expand returns the statements of a scene RIB with its archives expanded in place.
func (v *verifier) expand(parsed *ribFile) ([]located, error) {
	return expandArchivesLimit(parsed.path, parsed.statements, v.archiveSource, v.limit)
}

// archiveName applies archive-name-length and path-character to an archive name.
func (v *verifier) archiveName(file string, st rib.Statement, text, name string) {
	if len(name) >= maxArchiveNameLength {
		v.violate(Violation{Rule: RuleArchiveNameLength, File: file, Line: st.Line, Statement: text,
			Message: fmt.Sprintf("the archive name is %d bytes: names of %d bytes or more are not valid for orender", len(name), maxArchiveNameLength)})
	}
	if isAbsolute(name) {
		return
	}
	if problem := pathProblem(name); problem != "" {
		v.violate(Violation{Rule: RulePathCharacter, File: file, Line: st.Line, Statement: text, Message: problem})
	}
}

// absolutes finds the absolute paths of a statement. The name of a Display is left to the
// Display rules, and each element of a search path value is looked at on its own.
func (v *verifier) absolutes(file string, st rib.Statement, text string) {
	args := stringArguments(st)
	searchpath := st.Name == "Option" && len(args) > 0 && args[0].Text == "searchpath"
	skip := -1
	if st.Name == "Display" && len(args) > 0 {
		skip = args[0].Start
	}
	for i, token := range st.Tokens {
		if token.Kind != rib.String || token.Start == skip {
			continue
		}
		if searchpath {
			if i > 0 && token.Start != args[0].Start {
				for _, element := range strings.Split(token.Text, ":") {
					if strings.HasPrefix(element, "/") {
						v.absolute(file, token.Line, text, element)
					}
				}
			}
			continue
		}
		if isAbsolute(token.Text) {
			v.absolute(file, token.Line, text, token.Text)
		}
	}
}
