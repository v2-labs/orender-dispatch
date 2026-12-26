package jobmodel

// The names of the generated steps and the launcher they run (contracts/template-subset.md).
const (
	launcherCommand     = "orender-dispatch"
	stepCompileShaders  = "CompileShaders"
	stepBakeTextures    = "BakeTextures"
	stepRender          = "Render"
	graceSeconds        = 30
	defaultOutputDir    = "output"
	defaultGeneratedDir = "generated"
	defaultBundleRoot   = "."
	defaultOpenRender   = "auto"
)

// RenderJobSpec says what NewRenderJob generates. Frames is the canonical frame range, and
// ThreadsPerTask the default of the template's ThreadsPerTask parameter; the caller passes a
// positive count.
type RenderJobSpec struct {
	Name           string
	Frames         string
	ThreadsPerTask int
	WithShaders    bool
	WithTextures   bool
}

// NewRenderJob generates the template of contracts/template-subset.md: one pre-step for each of
// shaders and textures the spec asks for, and the frame step that depends on all of them.
func NewRenderJob(spec RenderJobSpec) Job {
	job := Job{
		SpecificationVersion: SpecificationVersion,
		Name:                 spec.Name,
		Parameters:           renderParameters(spec),
	}
	var preSteps []string
	if spec.WithShaders {
		preSteps = append(preSteps, stepCompileShaders)
		job.Steps = append(job.Steps, launcherStep(stepCompileShaders, "shaders", nil))
	}
	if spec.WithTextures {
		preSteps = append(preSteps, stepBakeTextures)
		job.Steps = append(job.Steps, launcherStep(stepBakeTextures, "textures", nil))
	}
	frame := launcherStep(stepRender, "render", preSteps)
	frame.ParameterSpace = &ParameterSpace{TaskParameterDefinitions: []TaskParameter{
		{Name: frameParameterName, Type: TaskParameterInt, Range: "{{Param.Frames}}"},
	}}
	job.Steps = append(job.Steps, frame)
	return job
}

func renderParameters(spec RenderJobSpec) []ParameterDefinition {
	directory, in, out := ObjectDirectory, DataFlowIn, DataFlowOut
	one := 1
	minThreads := IntValue(1)
	return []ParameterDefinition{
		{Name: "BundleRoot", Type: ParameterPath, ObjectType: &directory, DataFlow: &in, Default: valueOf(StringValue(defaultBundleRoot))},
		{Name: "OutputDir", Type: ParameterPath, ObjectType: &directory, DataFlow: &out, Default: valueOf(StringValue(defaultOutputDir))},
		{Name: "GeneratedDir", Type: ParameterPath, ObjectType: &directory, DataFlow: &out, Default: valueOf(StringValue(defaultGeneratedDir))},
		{Name: "Frames", Type: ParameterString, MinLength: &one, Default: valueOf(StringValue(spec.Frames))},
		{Name: "ThreadsPerTask", Type: ParameterInt, MinValue: &minThreads, Default: valueOf(IntValue(int64(spec.ThreadsPerTask)))},
		{Name: "OpenRenderHome", Type: ParameterString, MinLength: &one, Default: valueOf(StringValue(defaultOpenRender))},
	}
}

func valueOf(v Value) *Value { return &v }

// launcherStep returns a step that runs the launcher in the given mode and depends on the
// steps named.
func launcherStep(name, mode string, dependsOn []string) Step {
	args := []string{"launch", mode, "--bundle", "{{Param.BundleRoot}}"}
	if mode == "render" {
		args = append(args,
			"--output", "{{Param.OutputDir}}",
			"--generated", "{{Param.GeneratedDir}}",
			"--frame", "{{Task.Param.Frame}}",
			"--threads", "{{Param.ThreadsPerTask}}")
	} else {
		args = append(args, "--generated", "{{Param.GeneratedDir}}")
	}
	args = append(args, "--openrender-home", "{{Param.OpenRenderHome}}")
	period := graceSeconds
	step := Step{
		Name: name,
		Script: StepScript{Actions: StepActions{OnRun: Action{
			Command:     launcherCommand,
			Args:        args,
			Cancelation: &Cancelation{Mode: CancelNotifyThenTerminate, NotifyPeriodInSeconds: &period},
		}}},
	}
	for _, dependency := range dependsOn {
		step.Dependencies = append(step.Dependencies, Dependency{DependsOn: dependency})
	}
	return step
}
