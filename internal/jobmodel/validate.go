package jobmodel

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The rule ids of contracts/template-subset.md ("Validation rules").
const (
	RuleName               = "name"
	RuleIdentifier         = "identifier"
	RuleDuplicateStep      = "duplicate-step"
	RuleDuplicateParameter = "duplicate-parameter"
	RuleUnknownDependency  = "unknown-dependency"
	RuleDependencyCycle    = "dependency-cycle"
	RuleNoScript           = "no-script"
	RuleUnknownReference   = "unknown-reference"
	RuleReferenceScope     = "reference-scope"
	RuleRange              = "range"
	RulePathDefault        = "path-default"
	RuleTypeMismatch       = "type-mismatch"
	RuleLimit              = "limit"
	RuleFrameStep          = "frame-step"
	RuleChunking           = "chunking"
	RuleEnvironment        = "environment"
	RuleHostRequirement    = "host-requirement"
	RuleCancelation        = "cancelation"
	RuleUnsupported        = "unsupported"
	RuleDecode             = "decode"
)

// The limits of the supported OpenJD subset (data-model.md section 1).
const (
	maxJobNameLength        = 128
	maxStepNameLength       = 64
	maxDescriptionLength    = 2048
	maxParameters           = 50
	maxTaskParameters       = 16
	minNotifyPeriodSeconds  = 1
	maxNotifyPeriodSeconds  = 600
	frameParameterName      = "Frame"
	chunkingExtension       = "TASK_CHUNKING"
	identifierPatternString = `^[A-Za-z_][A-Za-z0-9_]{0,63}$`
)

var identifierPattern = regexp.MustCompile(identifierPatternString)

// ValidationError is one violation of the job model's rules. Path is the JSON path of the
// offending element, such as steps[2].dependencies[0].dependsOn, and Rule is one of the fixed
// rule ids.
type ValidationError struct {
	Path    string
	Rule    string
	Message string
}

// Error describes the violation.
func (e ValidationError) Error() string {
	return fmt.Sprintf("%s: %s (rule %s)", e.Path, e.Message, e.Rule)
}

// Validate checks a job against the rules of contracts/template-subset.md and returns every
// violation, joined with errors.Join. It returns nil for a valid job.
func Validate(job Job) error {
	v := &validator{job: job}
	v.run()
	if len(v.violations) == 0 {
		return nil
	}
	errs := make([]error, len(v.violations))
	for i, violation := range v.violations {
		errs[i] = violation
	}
	return errors.Join(errs...)
}

// Violations returns the ValidationErrors an error from Validate holds, in the order Validate
// found them. It returns nil for a nil error and for an error that holds none.
func Violations(err error) []ValidationError {
	var found []ValidationError
	var walk func(error)
	walk = func(err error) {
		switch e := err.(type) {
		case nil:
		case ValidationError:
			found = append(found, e)
		case interface{ Unwrap() []error }:
			for _, inner := range e.Unwrap() {
				walk(inner)
			}
		case interface{ Unwrap() error }:
			walk(e.Unwrap())
		}
	}
	walk(err)
	return found
}

// validator collects the violations of one Validate call.
type validator struct {
	job        Job
	violations []ValidationError
}

func (v *validator) add(path, rule, format string, args ...any) {
	v.violations = append(v.violations, ValidationError{Path: path, Rule: rule, Message: fmt.Sprintf(format, args...)})
}

func (v *validator) run() {
	v.jobFields()
	v.parameters()
	v.steps()
	v.frameStep()
	v.dependencyCycles()
	v.references()
	v.environments()
	v.hostRequirements()
}

// jobFields checks the version, the name, the description and the extensions.
func (v *validator) jobFields() {
	job := v.job
	if job.SpecificationVersion != SpecificationVersion {
		v.add("specificationVersion", RuleUnsupported, "must be %q, found %q", SpecificationVersion, job.SpecificationVersion)
	}
	v.checkName("name", job.Name, maxJobNameLength)
	if job.Description != nil && utf8.RuneCountInString(*job.Description) > maxDescriptionLength {
		v.add("description", RuleLimit, "at most %d characters, found %d", maxDescriptionLength, utf8.RuneCountInString(*job.Description))
	}
	for i, extension := range job.Extensions {
		if extension == chunkingExtension {
			v.add(fmt.Sprintf("extensions[%d]", i), RuleChunking, "the extension %s is not supported: tasks are not chunked", extension)
		} else {
			v.add(fmt.Sprintf("extensions[%d]", i), RuleUnsupported, "the extension %q is not supported", extension)
		}
	}
}

// checkName checks a job or step name: 1 to limit characters and no control character.
func (v *validator) checkName(path, name string, limit int) {
	length := utf8.RuneCountInString(name)
	switch {
	case length == 0:
		v.add(path, RuleName, "must not be empty")
	case length > limit:
		v.add(path, RuleName, "at most %d characters, found %d", limit, length)
	case strings.IndexFunc(name, unicode.IsControl) >= 0:
		v.add(path, RuleName, "must not contain a control character")
	}
}

func (v *validator) checkIdentifier(path, name string) {
	if !identifierPattern.MatchString(name) {
		v.add(path, RuleIdentifier, "%q is not an identifier: 1 to 64 letters, digits and underscores, not starting with a digit", name)
	}
}

// parameters checks the job parameter definitions.
func (v *validator) parameters() {
	parameters := v.job.Parameters
	if parameters != nil && (len(parameters) == 0 || len(parameters) > maxParameters) {
		v.add("parameterDefinitions", RuleLimit, "1 to %d parameters when present, found %d", maxParameters, len(parameters))
	}
	seen := map[string]bool{}
	for i := range parameters {
		p := &parameters[i]
		base := fmt.Sprintf("parameterDefinitions[%d]", i)
		v.checkIdentifier(base+".name", p.Name)
		if seen[p.Name] {
			v.add(base+".name", RuleDuplicateParameter, "the parameter %q is defined twice", p.Name)
		}
		seen[p.Name] = true
		v.parameter(base, p)
	}
}

func (v *validator) parameter(base string, p *ParameterDefinition) {
	switch p.Type {
	case ParameterString, ParameterInt, ParameterFloat, ParameterPath:
	default:
		v.add(base+".type", RuleUnsupported, "the parameter type %q is not supported", p.Type)
		return
	}
	numeric := p.Type == ParameterInt || p.Type == ParameterFloat
	textual := p.Type == ParameterString || p.Type == ParameterPath
	if p.Default != nil {
		v.checkValue(base+".default", p.Type, *p.Default)
		if p.Type == ParameterPath && p.Default.Kind == KindString {
			v.checkPathDefault(base+".default", p.Default.String)
		}
	}
	for i, allowed := range p.AllowedValues {
		v.checkValue(fmt.Sprintf("%s.allowedValues[%d]", base, i), p.Type, allowed)
	}
	for _, bound := range []struct {
		field string
		value *Value
	}{{"minValue", p.MinValue}, {"maxValue", p.MaxValue}} {
		switch {
		case bound.value == nil:
		case !numeric:
			v.add(base+"."+bound.field, RuleTypeMismatch, "%s applies to INT and FLOAT parameters, not %s", bound.field, p.Type)
		default:
			v.checkValue(base+"."+bound.field, p.Type, *bound.value)
		}
	}
	if numeric && p.MinValue != nil && p.MaxValue != nil && !boundsOrdered(*p.MinValue, *p.MaxValue) {
		v.add(base+".minValue", RuleLimit, "minValue is greater than maxValue")
	}
	for _, length := range []struct {
		field string
		value *int
	}{{"minLength", p.MinLength}, {"maxLength", p.MaxLength}} {
		switch {
		case length.value == nil:
		case !textual:
			v.add(base+"."+length.field, RuleTypeMismatch, "%s applies to STRING and PATH parameters, not %s", length.field, p.Type)
		case *length.value < 0:
			v.add(base+"."+length.field, RuleLimit, "%s must not be negative", length.field)
		}
	}
	if textual && p.MinLength != nil && p.MaxLength != nil && *p.MinLength > *p.MaxLength {
		v.add(base+".minLength", RuleLimit, "minLength is greater than maxLength")
	}
	v.pathOptions(base, p)
}

// pathOptions checks objectType and dataFlow, which belong to PATH parameters.
func (v *validator) pathOptions(base string, p *ParameterDefinition) {
	if p.ObjectType != nil {
		switch {
		case p.Type != ParameterPath:
			v.add(base+".objectType", RuleTypeMismatch, "objectType applies to PATH parameters, not %s", p.Type)
		case *p.ObjectType != ObjectFile && *p.ObjectType != ObjectDirectory:
			v.add(base+".objectType", RuleUnsupported, "the objectType %q is not supported (FILE or DIRECTORY)", *p.ObjectType)
		}
	}
	if p.DataFlow != nil {
		switch {
		case p.Type != ParameterPath:
			v.add(base+".dataFlow", RuleTypeMismatch, "dataFlow applies to PATH parameters, not %s", p.Type)
		case *p.DataFlow != DataFlowNone && *p.DataFlow != DataFlowIn && *p.DataFlow != DataFlowOut && *p.DataFlow != DataFlowInOut:
			v.add(base+".dataFlow", RuleUnsupported, "the dataFlow %q is not supported (NONE, IN, OUT or INOUT)", *p.DataFlow)
		}
	}
}

// checkValue reports a value that is not of the parameter's type.
func (v *validator) checkValue(path string, t ParameterType, value Value) {
	want := KindString
	switch t {
	case ParameterInt:
		want = KindInt
	case ParameterFloat:
		want = KindFloat
	}
	if value.Kind != want {
		v.add(path, RuleTypeMismatch, "a %s parameter takes %s, found %s", t, kindDescription(want), describeValue(value))
	}
}

func kindDescription(kind ValueKind) string {
	switch kind {
	case KindInt:
		return "an integer"
	case KindFloat:
		return "a number"
	}
	return "a string"
}

func describeValue(value Value) string {
	switch value.Kind {
	case KindInt:
		return fmt.Sprintf("the integer %d", value.Int)
	case KindFloat:
		return fmt.Sprintf("the number %g", value.Float)
	case KindString:
		return fmt.Sprintf("the string %q", value.String)
	}
	return "no value"
}

// boundsOrdered reports whether min <= max, and is true when the pair cannot be compared.
func boundsOrdered(min, max Value) bool {
	as := func(v Value) (float64, bool) {
		switch v.Kind {
		case KindInt:
			return float64(v.Int), true
		case KindFloat:
			return v.Float, true
		}
		return 0, false
	}
	low, lowOK := as(min)
	high, highOK := as(max)
	return !lowOK || !highOK || low <= high
}

// checkPathDefault reports a PATH default that is absolute or leaves the template directory.
func (v *validator) checkPathDefault(p, value string) {
	slashed := strings.ReplaceAll(value, `\`, "/")
	driveLetter := len(slashed) >= 2 && slashed[1] == ':' && unicode.IsLetter(rune(slashed[0]))
	if strings.HasPrefix(slashed, "/") || driveLetter {
		v.add(p, RulePathDefault, "the default %q must be a relative path", value)
		return
	}
	if cleaned := path.Clean(slashed); cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		v.add(p, RulePathDefault, "the default %q leaves the template directory", value)
	}
}

// steps checks each step: its name, dependencies, parameter space and script.
func (v *validator) steps() {
	steps := v.job.Steps
	if len(steps) == 0 {
		v.add("steps", RuleLimit, "a job needs at least one step")
	}
	index := map[string]int{}
	for i, step := range steps {
		if _, taken := index[step.Name]; !taken {
			index[step.Name] = i
		}
	}
	seen := map[string]bool{}
	for i := range steps {
		step := &steps[i]
		base := fmt.Sprintf("steps[%d]", i)
		v.checkName(base+".name", step.Name, maxStepNameLength)
		if seen[step.Name] {
			v.add(base+".name", RuleDuplicateStep, "the step %q is defined twice", step.Name)
		}
		seen[step.Name] = true
		v.dependencies(base, step, index)
		v.parameterSpace(base, step)
		v.action(base+".script.actions.onRun", step.Script.Actions.OnRun)
	}
}

func (v *validator) dependencies(base string, step *Step, index map[string]int) {
	if step.Dependencies != nil && len(step.Dependencies) == 0 {
		v.add(base+".dependencies", RuleLimit, "at least one dependency when the list is present")
	}
	for j, dependency := range step.Dependencies {
		p := fmt.Sprintf("%s.dependencies[%d].dependsOn", base, j)
		if dependency.DependsOn == step.Name {
			v.add(p, RuleUnknownDependency, "the step %q depends on itself", step.Name)
		} else if _, known := index[dependency.DependsOn]; !known {
			v.add(p, RuleUnknownDependency, "the step %q does not exist", dependency.DependsOn)
		}
	}
}

func (v *validator) parameterSpace(base string, step *Step) {
	space := step.ParameterSpace
	if space == nil {
		return
	}
	defs := space.TaskParameterDefinitions
	p := base + ".parameterSpace.taskParameterDefinitions"
	if len(defs) == 0 || len(defs) > maxTaskParameters {
		v.add(p, RuleLimit, "1 to %d task parameters, found %d", maxTaskParameters, len(defs))
	}
	for i, def := range defs {
		entry := fmt.Sprintf("%s[%d]", p, i)
		v.checkIdentifier(entry+".name", def.Name)
		switch def.Type {
		case TaskParameterInt:
		case TaskParameterChunkInt:
			v.add(entry+".type", RuleChunking, "CHUNK[INT] task parameters are not supported: one task renders one frame")
		default:
			v.add(entry+".type", RuleUnsupported, "the task parameter type %q is not supported (INT only)", def.Type)
		}
	}
}

// action checks the onRun action of a step.
func (v *validator) action(base string, action Action) {
	if action.Command == "" {
		v.add(base+".command", RuleNoScript, "the step has no command to run")
	}
	if action.Timeout != nil && *action.Timeout <= 0 {
		v.add(base+".timeout", RuleLimit, "the timeout must be a positive number of seconds, found %d", *action.Timeout)
	}
	cancel := action.Cancelation
	if cancel == nil {
		return
	}
	switch cancel.Mode {
	case CancelTerminate, CancelNotifyThenTerminate:
	default:
		v.add(base+".cancelation.mode", RuleCancelation, "the mode %q is not TERMINATE or NOTIFY_THEN_TERMINATE", cancel.Mode)
	}
	period := cancel.NotifyPeriodInSeconds
	switch {
	case period == nil:
	case cancel.Mode == CancelTerminate:
		v.add(base+".cancelation.notifyPeriodInSeconds", RuleCancelation, "a notify period needs the mode NOTIFY_THEN_TERMINATE")
	case *period < minNotifyPeriodSeconds || *period > maxNotifyPeriodSeconds:
		v.add(base+".cancelation.notifyPeriodInSeconds", RuleCancelation,
			"the notify period must be %d to %d seconds, found %d", minNotifyPeriodSeconds, maxNotifyPeriodSeconds, *period)
	}
}

// isFrameStep reports whether a step has the Frame task parameter.
func isFrameStep(step Step) bool {
	if step.ParameterSpace == nil {
		return false
	}
	for _, def := range step.ParameterSpace.TaskParameterDefinitions {
		if def.Name == frameParameterName {
			return true
		}
	}
	return false
}

// frameStep checks that exactly one step renders frames, that it depends on every other step,
// and that no other step has a parameter space.
func (v *validator) frameStep() {
	steps := v.job.Steps
	var frames []int
	for i, step := range steps {
		switch {
		case isFrameStep(step):
			frames = append(frames, i)
		case step.ParameterSpace != nil:
			v.add(fmt.Sprintf("steps[%d].parameterSpace", i), RuleFrameStep, "a pre-step runs one task and has no parameter space")
		}
	}
	if len(frames) != 1 {
		if len(steps) > 0 {
			v.add("steps", RuleFrameStep, "exactly one step must have the %s task parameter, found %d", frameParameterName, len(frames))
		}
		return
	}
	frame := frames[0]
	depends := map[string]bool{}
	for _, dependency := range steps[frame].Dependencies {
		depends[dependency.DependsOn] = true
	}
	for i, step := range steps {
		if i != frame && !depends[step.Name] {
			v.add(fmt.Sprintf("steps[%d].dependencies", frame), RuleFrameStep,
				"the frame step %q must depend on the pre-step %q", steps[frame].Name, step.Name)
		}
	}
}

// dependencyCycles reports each cycle once, at its first step in declaration order.
func (v *validator) dependencyCycles() {
	steps := v.job.Steps
	index := map[string]int{}
	for i := len(steps) - 1; i >= 0; i-- {
		index[steps[i].Name] = i
	}
	edges := make([][]int, len(steps))
	for i, step := range steps {
		for _, dependency := range step.Dependencies {
			if j, known := index[dependency.DependsOn]; known && j != i {
				edges[i] = append(edges[i], j)
			}
		}
	}
	for _, component := range stronglyConnected(edges) {
		if len(component) < 2 {
			continue
		}
		names := make([]string, 0, len(component)+1)
		for _, i := range component {
			names = append(names, steps[i].Name)
		}
		names = append(names, steps[component[0]].Name)
		v.add(fmt.Sprintf("steps[%d]", component[0]), RuleDependencyCycle, "the steps depend on each other in a cycle: %s", strings.Join(names, " -> "))
	}
}

// stronglyConnected returns the strongly connected components of a graph (Tarjan), each sorted
// by step index, in the order of their first step.
func stronglyConnected(edges [][]int) [][]int {
	n := len(edges)
	order := make([]int, n)
	low := make([]int, n)
	onStack := make([]bool, n)
	for i := range order {
		order[i] = -1
	}
	var stack []int
	var components [][]int
	counter := 0
	var visit func(int)
	visit = func(node int) {
		order[node], low[node] = counter, counter
		counter++
		stack = append(stack, node)
		onStack[node] = true
		for _, next := range edges[node] {
			if order[next] == -1 {
				visit(next)
				low[node] = min(low[node], low[next])
			} else if onStack[next] {
				low[node] = min(low[node], order[next])
			}
		}
		if low[node] != order[node] {
			return
		}
		var component []int
		for {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[top] = false
			component = append(component, top)
			if top == node {
				break
			}
		}
		slices.Sort(component)
		components = append(components, component)
	}
	for node := range edges {
		if order[node] == -1 {
			visit(node)
		}
	}
	slices.SortFunc(components, func(a, b []int) int { return a[0] - b[0] })
	return components
}

// DecodeViolation turns an error of Decode into a ValidationError with rule "decode": the path
// of a DecodeError, or none for another error. A template that cannot be decoded has no other
// rule to name.
func DecodeViolation(err error) ValidationError {
	var decode *DecodeError
	if errors.As(err, &decode) {
		return ValidationError{Path: decode.Path, Rule: RuleDecode, Message: decode.Message}
	}
	return ValidationError{Rule: RuleDecode, Message: err.Error()}
}
