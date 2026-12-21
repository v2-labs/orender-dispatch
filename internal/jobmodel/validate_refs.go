package jobmodel

import (
	"fmt"
	"strconv"

	"github.com/v2-labs/orender-dispatch/internal/formatstring"
	"github.com/v2-labs/orender-dispatch/internal/framerange"
)

// scope says which kinds of reference a field of the template may hold.
type scope struct {
	task    bool // Task.Param and Task.RawParam
	session bool // Session.*
}

// jobCreationScope is for fields resolved when the job is created: only Param and RawParam.
func jobCreationScope() scope { return scope{} }

// hostScope is for fields resolved on the host that runs a task.
func hostScope() scope { return scope{task: true, session: true} }

// references checks every format string of the template: the job name, each task range, each
// command and each argument.
func (v *validator) references() {
	params := map[string]*ParameterDefinition{}
	for i := range v.job.Parameters {
		params[v.job.Parameters[i].Name] = &v.job.Parameters[i]
	}
	v.checkReferences("name", v.job.Name, jobCreationScope(), params, nil)
	for i, step := range v.job.Steps {
		base := fmt.Sprintf("steps[%d]", i)
		tasks := map[string]bool{}
		if step.ParameterSpace != nil {
			for _, def := range step.ParameterSpace.TaskParameterDefinitions {
				tasks[def.Name] = true
			}
			for j, def := range step.ParameterSpace.TaskParameterDefinitions {
				v.checkRange(fmt.Sprintf("%s.parameterSpace.taskParameterDefinitions[%d].range", base, j), def, params)
			}
		}
		onRun := base + ".script.actions.onRun"
		action := step.Script.Actions.OnRun
		v.checkReferences(onRun+".command", action.Command, hostScope(), params, tasks)
		for j, arg := range action.Args {
			v.checkReferences(fmt.Sprintf("%s.args[%d]", onRun, j), arg, hostScope(), params, tasks)
		}
	}
}

// checkReferences reports each reference in text that names nothing or is out of scope, and
// returns whether the text is free of such problems.
func (v *validator) checkReferences(path, text string, allowed scope, params map[string]*ParameterDefinition, tasks map[string]bool) bool {
	refs, err := formatstring.References(text)
	if err != nil {
		v.add(path, RuleUnknownReference, "%v", err)
		return false
	}
	clean := true
	for _, ref := range refs {
		switch ref.Scope {
		case formatstring.ScopeParam, formatstring.ScopeRawParam:
			if params[ref.Name] == nil {
				v.add(path, RuleUnknownReference, "{{%s.%s}} names no job parameter", ref.Scope, ref.Name)
				clean = false
			}
		case formatstring.ScopeTaskParam, formatstring.ScopeTaskRawParam:
			switch {
			case !allowed.task:
				v.add(path, RuleReferenceScope, "{{%s.%s}} is not available here: the field is resolved when the job is created", ref.Scope, ref.Name)
				clean = false
			case !tasks[ref.Name]:
				v.add(path, RuleUnknownReference, "{{%s.%s}} names no task parameter of this step", ref.Scope, ref.Name)
				clean = false
			}
		case formatstring.ScopeSession:
			if !allowed.session {
				v.add(path, RuleReferenceScope, "{{%s.%s}} is not available here: the field is resolved when the job is created", ref.Scope, ref.Name)
				clean = false
			}
		}
	}
	return clean
}

// checkRange checks that a task parameter's range is an integer range once Param references
// are replaced by the parameters' defaults. A range that names a parameter with no default
// cannot be checked until the job is created, and is accepted.
func (v *validator) checkRange(path string, def TaskParameter, params map[string]*ParameterDefinition) {
	if def.Type != TaskParameterInt {
		return
	}
	if !v.checkReferences(path, def.Range, jobCreationScope(), params, nil) {
		return
	}
	resolved, err := formatstring.Resolve(def.Range, defaultsLookup{params})
	if err != nil {
		return
	}
	if _, err := framerange.Parse(resolved); err != nil {
		v.add(path, RuleRange, "%q is not an integer range: %v", resolved, err)
	}
}

// defaultsLookup answers a Param reference with the parameter's default, and fails for a
// parameter that has none.
type defaultsLookup struct {
	params map[string]*ParameterDefinition
}

// Value implements formatstring.Lookup.
func (l defaultsLookup) Value(ref formatstring.Reference) (string, error) {
	p := l.params[ref.Name]
	if p == nil || p.Default == nil {
		return "", fmt.Errorf("the parameter %q has no default", ref.Name)
	}
	switch p.Default.Kind {
	case KindInt:
		return strconv.FormatInt(p.Default.Int, 10), nil
	case KindFloat:
		return strconv.FormatFloat(p.Default.Float, 'g', -1, 64), nil
	}
	return p.Default.String, nil
}
