package bundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/v2-labs/orender-dispatch/internal/jobmodel"
)

// AbsolutePath is an absolute path found where the bundle holds only relative ones.
type AbsolutePath struct {
	File      string `json:"file"`
	Line      int    `json:"line"`
	Statement string `json:"statement"`
	Path      string `json:"path"`
}

// Violation is a failure of a rule of contracts/bundle-format.md ("Verification rules"), or a
// note when it is in Report.Notes. Line is 0 when the rule concerns a whole file.
type Violation struct {
	Rule      string `json:"rule"`
	File      string `json:"file,omitempty"`
	Line      int    `json:"line,omitempty"`
	Statement string `json:"statement,omitempty"`
	Message   string `json:"message"`
}

// Report is what bundle verify found. Every failure of the bundle is in it, found in one pass.
// Procedurals, Native and Notes are information: they never make Valid false.
type Report struct {
	Missing        []string                   `json:"missing"`
	Changed        []string                   `json:"changed"`
	Unreferenced   []string                   `json:"unreferenced"`
	AbsolutePaths  []AbsolutePath             `json:"absolute_paths"`
	RuleViolations []Violation                `json:"rule_violations"`
	TemplateErrors []jobmodel.ValidationError `json:"template_errors"`
	Procedurals    []ProceduralFlag           `json:"procedurals"`
	Native         []NativeFlag               `json:"native"`
	Notes          []Violation                `json:"notes"`
	// Displays is every Display statement the RIB scan found, with its type. Run decides the
	// display types against the install it locates (cli.md, step 4) and has no other way to
	// learn them. It is not part of the text or the JSON.
	Displays []DisplayUse `json:"-"`
}

// Valid reports whether the bundle passed every rule that makes it fail.
func (r Report) Valid() bool {
	return len(r.Missing) == 0 && len(r.Changed) == 0 && len(r.Unreferenced) == 0 &&
		len(r.AbsolutePaths) == 0 && len(r.RuleViolations) == 0 && len(r.TemplateErrors) == 0
}

// withEmptyLists returns r with every nil list empty, so that JSON holds [] and never null.
func (r Report) withEmptyLists() Report {
	if r.Missing == nil {
		r.Missing = []string{}
	}
	if r.Changed == nil {
		r.Changed = []string{}
	}
	if r.Unreferenced == nil {
		r.Unreferenced = []string{}
	}
	if r.AbsolutePaths == nil {
		r.AbsolutePaths = []AbsolutePath{}
	}
	if r.RuleViolations == nil {
		r.RuleViolations = []Violation{}
	}
	if r.TemplateErrors == nil {
		r.TemplateErrors = []jobmodel.ValidationError{}
	}
	if r.Procedurals == nil {
		r.Procedurals = []ProceduralFlag{}
	}
	if r.Native == nil {
		r.Native = []NativeFlag{}
	}
	if r.Notes == nil {
		r.Notes = []Violation{}
	}
	return r
}

// Text renders the report for a terminal: one line for each finding, then "ok" when none of
// them makes the bundle fail. A line starts with what it is, as in "changed scene/set.rib", or
// with the id of the rule it breaks.
func (r Report) Text() string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	for _, p := range r.Missing {
		line("missing %s", p)
	}
	for _, p := range r.Changed {
		line("changed %s", p)
	}
	for _, p := range r.Unreferenced {
		line("unreferenced %s", p)
	}
	for _, a := range r.AbsolutePaths {
		line("absolute-path %s: %s in %s", location(a.File, a.Line), a.Path, a.Statement)
	}
	for _, v := range r.RuleViolations {
		line("%s", violationText(v.Rule, v))
	}
	for _, e := range r.TemplateErrors {
		line("template %s: %s", e.Path, e.Message)
	}
	for _, p := range r.Procedurals {
		line("procedural %s %s", p.Kind, location(p.File, p.Line))
	}
	for _, n := range r.Native {
		line("native %s %s", n.Kind, n.Path)
	}
	for _, v := range r.Notes {
		line("note %s", violationText(v.Rule, v))
	}
	if r.Valid() {
		line("ok")
	}
	return b.String()
}

// location is "file:line", or "file" when the finding concerns the whole file.
func location(file string, line int) string {
	if line == 0 {
		return file
	}
	return fmt.Sprintf("%s:%d", file, line)
}

// violationText is "rule file:line: message", leaving out the location when there is none.
func violationText(rule string, v Violation) string {
	if v.File == "" {
		return fmt.Sprintf("%s: %s", rule, v.Message)
	}
	return fmt.Sprintf("%s %s: %s", rule, location(v.File, v.Line), v.Message)
}

// templateError is a jobmodel.ValidationError as it is written in JSON.
type templateError struct {
	Path    string `json:"path"`
	Rule    string `json:"rule"`
	Message string `json:"message"`
}

// JSON renders the report as one JSON object on one line. Every list is written, empty when
// there is nothing in it.
func (r Report) JSON() ([]byte, error) {
	r = r.withEmptyLists()
	errs := make([]templateError, 0, len(r.TemplateErrors))
	for _, e := range r.TemplateErrors {
		errs = append(errs, templateError{e.Path, e.Rule, e.Message})
	}
	return marshalJSON(struct {
		Valid          bool             `json:"valid"`
		Missing        []string         `json:"missing"`
		Changed        []string         `json:"changed"`
		Unreferenced   []string         `json:"unreferenced"`
		AbsolutePaths  []AbsolutePath   `json:"absolute_paths"`
		RuleViolations []Violation      `json:"rule_violations"`
		TemplateErrors []templateError  `json:"template_errors"`
		Procedurals    []ProceduralFlag `json:"procedurals"`
		Native         []NativeFlag     `json:"native"`
		Notes          []Violation      `json:"notes"`
	}{r.Valid(), r.Missing, r.Changed, r.Unreferenced, r.AbsolutePaths, r.RuleViolations, errs, r.Procedurals, r.Native, r.Notes})
}

// marshalJSON renders a value as one line of JSON that writes <, > and & as they are, so that
// every --json output reads the same.
func marshalJSON(v any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}
