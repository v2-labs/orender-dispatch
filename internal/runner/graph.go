package runner

import (
	"fmt"
	"slices"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/framerange"
	"github.com/v2-labs/orender-dispatch/internal/jobmodel"
	"github.com/v2-labs/orender-dispatch/internal/progress"
)

// The reasons a task or a step is cancelled (contracts/progress-events.md).
const (
	ReasonDependencyFailed = "dependency-failed"
	ReasonRunCancelled     = "run-cancelled"
	ReasonUserCancelled    = "user-cancelled"
	// ReasonOutputsMatch is why a resumed run skips a task.
	ReasonOutputsMatch = "outputs-match"
)

// Task is one unit of work: a pre-step, or one frame of the frame step.
type Task struct {
	// ID is the step name for a pre-step and <step>/frame=<n> for a frame task.
	ID     string
	Step   string
	Frames []int
	// Argv is the resolved command and arguments of the step's onRun.
	Argv []string
	// ExpectedOutputs are relative to the bundle root.
	ExpectedOutputs []string
	MaxAttempts     int
	// Grace is the step's notifyPeriodInSeconds.
	Grace time.Duration
}

// StepSpec is a step and its tasks, for NewGraph.
type StepSpec struct {
	Name      string
	DependsOn []string
	Tasks     []Task
}

// Cancelled is a task that a change cancelled, and why.
type Cancelled struct {
	ID     string
	Reason string
}

// StepChange is a step that reached a state, and why when it failed or was cancelled.
type StepChange struct {
	Step   string
	State  string
	Reason string
}

// Changes are what one change of the graph caused beyond the task itself.
type Changes struct {
	Cancelled []Cancelled
	Steps     []StepChange
}

// taskState adds the states of a task that has not ended to the terminal ones of progress.
const (
	stateQueued  = progress.StateQueued
	stateRunning = "running"
)

// Graph tracks which tasks may run and what each state change causes. It is not safe for
// concurrent use: the scheduler owns it.
type Graph struct {
	steps []*stepNode // in dependency order
	tasks []*taskNode // in dependency order
	byID  map[string]*taskNode
	step  map[string]*stepNode
}

type stepNode struct {
	name      string
	dependsOn []*stepNode
	tasks     []*taskNode
	started   bool
	ended     bool
}

type taskNode struct {
	task  Task
	step  *stepNode
	state string
}

// NewGraph orders the steps by their dependencies. An unknown dependency, a cycle and a task id
// used twice are errors.
func NewGraph(specs []StepSpec) (*Graph, error) {
	g := &Graph{byID: map[string]*taskNode{}, step: map[string]*stepNode{}}
	for _, spec := range specs {
		if g.step[spec.Name] != nil {
			return nil, fmt.Errorf("runner: step %q is defined twice", spec.Name)
		}
		node := &stepNode{name: spec.Name}
		g.step[spec.Name] = node
		for _, task := range spec.Tasks {
			if g.byID[task.ID] != nil {
				return nil, fmt.Errorf("runner: task %q is defined twice", task.ID)
			}
			t := &taskNode{task: task, step: node, state: stateQueued}
			node.tasks = append(node.tasks, t)
			g.byID[task.ID] = t
		}
	}
	for _, spec := range specs {
		for _, name := range spec.DependsOn {
			dep := g.step[name]
			if dep == nil {
				return nil, fmt.Errorf("runner: step %q depends on %q, which does not exist", spec.Name, name)
			}
			g.step[spec.Name].dependsOn = append(g.step[spec.Name].dependsOn, dep)
		}
	}
	placed := map[*stepNode]bool{}
	for len(g.steps) < len(specs) {
		progressed := false
		for _, spec := range specs {
			node := g.step[spec.Name]
			if placed[node] || slices.ContainsFunc(node.dependsOn, func(d *stepNode) bool { return !placed[d] }) {
				continue
			}
			placed[node] = true
			g.steps = append(g.steps, node)
			g.tasks = append(g.tasks, node.tasks...)
			progressed = true
		}
		if !progressed {
			return nil, fmt.Errorf("runner: the steps depend on each other in a cycle")
		}
	}
	return g, nil
}

// Tasks lists every task in dependency order.
func (g *Graph) Tasks() []Task {
	out := make([]Task, len(g.tasks))
	for i, t := range g.tasks {
		out[i] = t.task
	}
	return out
}

// StepInfo names a step and counts its tasks.
type StepInfo struct {
	Name  string
	Tasks int
}

// Steps lists the steps in dependency order.
func (g *Graph) Steps() []StepInfo {
	out := make([]StepInfo, len(g.steps))
	for i, s := range g.steps {
		out[i] = StepInfo{Name: s.name, Tasks: len(s.tasks)}
	}
	return out
}

// Ready lists the queued tasks whose steps' dependencies have all succeeded, in order.
func (g *Graph) Ready() []string {
	var out []string
	for _, t := range g.tasks {
		if t.state == stateQueued && g.dependenciesSucceeded(t.step) {
			out = append(out, t.task.ID)
		}
	}
	return out
}

// dependenciesSucceeded reports whether every task of every step that s depends on succeeded or
// was skipped.
func (g *Graph) dependenciesSucceeded(s *stepNode) bool {
	for _, dep := range s.dependsOn {
		for _, t := range dep.tasks {
			if t.state != progress.StateSucceeded && t.state != progress.StateSkipped {
				return false
			}
		}
	}
	return true
}

// Begin marks a queued task running, and its step started.
func (g *Graph) Begin(id string) []StepChange {
	t := g.byID[id]
	t.state = stateRunning
	if t.step.started {
		return nil
	}
	t.step.started = true
	return []StepChange{{Step: t.step.name, State: progress.StateStarted}}
}

// Finish marks a running task succeeded, failed or cancelled. reason explains a failure or a
// cancellation. A failed or cancelled task cancels the queued tasks of the steps that depend on
// its step, and the step ends when its last task does.
func (g *Graph) Finish(id, state, reason string) Changes {
	t := g.byID[id]
	t.state = state
	var changes Changes
	if state == progress.StateFailed || state == progress.StateCancelled {
		g.cancelDependants(t.step, ReasonDependencyFailed, &changes)
	}
	g.settle(&changes, map[*stepNode]string{t.step: reason})
	return changes
}

// Skip marks a queued task skipped: an earlier run did it and its outputs still match (resume).
// The tasks of the steps that depend on it may start, as after a success.
func (g *Graph) Skip(id string) Changes {
	t := g.byID[id]
	t.state = progress.StateSkipped
	var changes Changes
	g.settle(&changes, nil)
	return changes
}

// cancelDependants cancels every queued task of a step that depends, directly or not, on s.
func (g *Graph) cancelDependants(s *stepNode, reason string, changes *Changes) {
	for _, step := range g.steps {
		if step == s || !g.dependsOn(step, s) {
			continue
		}
		for _, t := range step.tasks {
			if t.state == stateQueued {
				t.state = progress.StateCancelled
				changes.Cancelled = append(changes.Cancelled, Cancelled{ID: t.task.ID, Reason: reason})
			}
		}
	}
}

func (g *Graph) dependsOn(step, target *stepNode) bool {
	for _, dep := range step.dependsOn {
		if dep == target || g.dependsOn(dep, target) {
			return true
		}
	}
	return false
}

// CancelQueued cancels every task that has not begun.
func (g *Graph) CancelQueued(reason string) Changes {
	var changes Changes
	for _, t := range g.tasks {
		if t.state == stateQueued {
			t.state = progress.StateCancelled
			changes.Cancelled = append(changes.Cancelled, Cancelled{ID: t.task.ID, Reason: reason})
		}
	}
	g.settle(&changes, nil)
	return changes
}

// settle ends every step whose tasks are all terminal and adds its state to changes. reasons
// gives the explanation to use for a step that failed because of the task just finished.
func (g *Graph) settle(changes *Changes, reasons map[*stepNode]string) {
	for _, step := range g.steps {
		if step.ended || len(step.tasks) == 0 {
			continue
		}
		var failed, cancelled *taskNode
		allDone := true
		for _, t := range step.tasks {
			switch t.state {
			case progress.StateSucceeded, progress.StateSkipped:
			case progress.StateFailed:
				failed = cmpFirst(failed, t)
			case progress.StateCancelled:
				cancelled = cmpFirst(cancelled, t)
			default:
				allDone = false
			}
		}
		if !allDone {
			continue
		}
		step.ended = true
		switch {
		case failed != nil:
			reason := reasons[step]
			if reason == "" {
				reason = "task " + failed.task.ID + " failed"
			}
			changes.Steps = append(changes.Steps, StepChange{Step: step.name, State: progress.StateFailed, Reason: reason})
		case cancelled != nil:
			reason := g.cancelReason(step, changes, reasons)
			changes.Steps = append(changes.Steps, StepChange{Step: step.name, State: progress.StateCancelled, Reason: reason})
		default:
			changes.Steps = append(changes.Steps, StepChange{Step: step.name, State: progress.StateSucceeded})
		}
	}
}

func cmpFirst(current, candidate *taskNode) *taskNode {
	if current != nil {
		return current
	}
	return candidate
}

// cancelReason is why a step was cancelled: the reason its tasks were cancelled with.
func (g *Graph) cancelReason(step *stepNode, changes *Changes, reasons map[*stepNode]string) string {
	for _, c := range changes.Cancelled {
		if g.byID[c.ID].step == step {
			return c.Reason
		}
	}
	if r := reasons[step]; r != "" {
		return r
	}
	return ReasonRunCancelled
}

// Done reports whether every task is terminal.
func (g *Graph) Done() bool {
	return !slices.ContainsFunc(g.tasks, func(t *taskNode) bool { return t.state == stateQueued || t.state == stateRunning })
}

// Counts are the numbers of tasks in each terminal state.
func (g *Graph) Counts() progress.Counts {
	var c progress.Counts
	for _, t := range g.tasks {
		switch t.state {
		case progress.StateSucceeded:
			c.Succeeded++
		case progress.StateFailed:
			c.Failed++
		case progress.StateCancelled:
			c.Cancelled++
		case progress.StateSkipped:
			c.Skipped++
		}
	}
	return c
}

// GraphInput is what BuildGraph reads.
type GraphInput struct {
	Job         jobmodel.Job
	Manifest    bundle.Manifest
	Params      *Params
	MaxAttempts int
}

// frameParameter is the name of the frame step's task parameter (data-model.md).
const frameParameter = "Frame"

// defaultGrace is the grace period of a step whose template names none (P-2).
const defaultGrace = 30 * time.Second

// BuildGraph makes the tasks of a job: one for each step with no task parameter, one for each
// frame of the frame step's range.
func BuildGraph(in GraphInput) (*Graph, error) {
	var specs []StepSpec
	for _, step := range in.Job.Steps {
		spec := StepSpec{Name: step.Name}
		for _, dep := range step.Dependencies {
			spec.DependsOn = append(spec.DependsOn, dep.DependsOn)
		}
		grace := defaultGrace
		if c := step.Script.Actions.OnRun.Cancelation; c != nil && c.NotifyPeriodInSeconds != nil {
			grace = time.Duration(*c.NotifyPeriodInSeconds) * time.Second
		}
		add := func(id string, frames []int, task map[string]int) error {
			argv, err := in.Params.ResolveAction(step.Script.Actions.OnRun, task)
			if err != nil {
				return fmt.Errorf("runner: step %s: %w", step.Name, err)
			}
			spec.Tasks = append(spec.Tasks, Task{
				ID: id, Step: step.Name, Frames: frames, Argv: argv, ExpectedOutputs: expectedOutputs(in.Manifest, argv, task),
				MaxAttempts: in.MaxAttempts, Grace: grace,
			})
			return nil
		}
		if step.ParameterSpace == nil || len(step.ParameterSpace.TaskParameterDefinitions) == 0 {
			if err := add(step.Name, []int{}, nil); err != nil {
				return nil, err
			}
		} else {
			def := step.ParameterSpace.TaskParameterDefinitions[0]
			text, err := in.Params.Resolve(def.Range, nil)
			if err != nil {
				return nil, fmt.Errorf("runner: the range of %s.%s: %w", step.Name, def.Name, err)
			}
			frames, err := framerange.Parse(text)
			if err != nil {
				return nil, fmt.Errorf("%w Frames: %v", ErrParam, err)
			}
			for _, n := range frames {
				id := fmt.Sprintf("%s/frame=%d", step.Name, n)
				if err := add(id, []int{n}, map[string]int{def.Name: n}); err != nil {
					return nil, err
				}
			}
		}
		specs = append(specs, spec)
	}
	return NewGraph(specs)
}

// expectedOutputs are the files a task must leave, from the launcher mode its command runs
// (contracts/launcher.md): the manifest's outputs of the frame for render, the generated objects
// of the pre-step entries for shaders and textures. Any other command has none.
func expectedOutputs(m bundle.Manifest, argv []string, task map[string]int) []string {
	if len(argv) < 3 || argv[1] != "launch" {
		return nil
	}
	switch argv[2] {
	case "render":
		return slices.Clone(m.FrameOutputs(task[frameParameter]))
	case "shaders":
		var out []string
		for _, s := range m.Presteps.Shaders {
			out = append(out, bundle.GeneratedDir+"/"+bundle.ShadersDir+"/"+s.Output)
		}
		return out
	case "textures":
		var out []string
		for _, s := range m.Presteps.Textures {
			out = append(out, bundle.GeneratedDir+"/"+bundle.TexturesDir+"/"+s.Output)
		}
		return out
	}
	return nil
}
