package jobmodel

import (
	"reflect"
	"strings"
	"testing"
)

func teapotSpec(withShaders, withTextures bool) RenderJobSpec {
	return RenderJobSpec{Name: "teapot", Frames: "1-10", ThreadsPerTask: 2, WithShaders: withShaders, WithTextures: withTextures}
}

func TestNewRenderJobEqualsTheHandWrittenTemplates(t *testing.T) {
	tests := []struct {
		file string
		spec RenderJobSpec
	}{
		{"valid/render-prestep.json", teapotSpec(true, true)},
		{"valid/render-only.json", teapotSpec(false, false)},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			got := NewRenderJob(tc.spec)
			want := decodeFixture(t, tc.file)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("NewRenderJob differs from %s:\n got %+v\nwant %+v", tc.file, got, want)
			}
		})
	}
}

func TestNewRenderJobPreStepCombinations(t *testing.T) {
	tests := []struct {
		name         string
		withShaders  bool
		withTextures bool
		steps        []string
		frameDepends []string
	}{
		{"shaders and textures", true, true, []string{"CompileShaders", "BakeTextures", "Render"}, []string{"CompileShaders", "BakeTextures"}},
		{"shaders only", true, false, []string{"CompileShaders", "Render"}, []string{"CompileShaders"}},
		{"textures only", false, true, []string{"BakeTextures", "Render"}, []string{"BakeTextures"}},
		{"neither", false, false, []string{"Render"}, nil},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			job := NewRenderJob(teapotSpec(tc.withShaders, tc.withTextures))
			if len(job.Steps) == 0 {
				t.Fatal("the job has no step")
			}
			var steps, depends []string
			for _, step := range job.Steps {
				steps = append(steps, step.Name)
			}
			for _, dependency := range job.Steps[len(job.Steps)-1].Dependencies {
				depends = append(depends, dependency.DependsOn)
			}
			if !reflect.DeepEqual(steps, tc.steps) || !reflect.DeepEqual(depends, tc.frameDepends) {
				t.Fatalf("steps %v depends %v, want %v and %v", steps, depends, tc.steps, tc.frameDepends)
			}
			if err := Validate(job); err != nil {
				t.Fatalf("the generated template does not validate: %v", err)
			}
		})
	}
}

func TestNewRenderJobParametersAndFrameStep(t *testing.T) {
	job := NewRenderJob(RenderJobSpec{Name: "My Scene", Frames: "5,7-9", ThreadsPerTask: 4, WithShaders: true})
	if job.SpecificationVersion != "jobtemplate-2023-09" || job.Name != "My Scene" {
		t.Fatalf("version %q, name %q", job.SpecificationVersion, job.Name)
	}
	if job.Description != nil || job.Extensions != nil || job.JobEnvironments != nil {
		t.Fatalf("the generated job has a description, extensions or environments: %+v", job)
	}
	type shape struct {
		name       string
		kind       ParameterType
		objectType ObjectType
		dataFlow   DataFlow
		def        Value
	}
	want := []shape{
		{"BundleRoot", ParameterPath, ObjectDirectory, DataFlowIn, StringValue(".")},
		{"OutputDir", ParameterPath, ObjectDirectory, DataFlowOut, StringValue("output")},
		{"GeneratedDir", ParameterPath, ObjectDirectory, DataFlowOut, StringValue("generated")},
		{"Frames", ParameterString, "", "", StringValue("5,7-9")},
		{"ThreadsPerTask", ParameterInt, "", "", IntValue(4)},
		{"OpenRenderHome", ParameterString, "", "", StringValue("auto")},
	}
	if len(job.Parameters) != len(want) {
		t.Fatalf("%d parameters, want %d", len(job.Parameters), len(want))
	}
	for i, w := range want {
		p := job.Parameters[i]
		var got shape
		got.name, got.kind = p.Name, p.Type
		if p.ObjectType != nil {
			got.objectType = *p.ObjectType
		}
		if p.DataFlow != nil {
			got.dataFlow = *p.DataFlow
		}
		if p.Default != nil {
			got.def = *p.Default
		}
		if got != w {
			t.Errorf("parameter %d = %+v, want %+v", i, got, w)
		}
	}
	if m := job.Parameters[4].MinValue; m == nil || *m != IntValue(1) {
		t.Errorf("ThreadsPerTask minValue = %v, want 1", m)
	}
	for _, i := range []int{3, 5} {
		if m := job.Parameters[i].MinLength; m == nil || *m != 1 {
			t.Errorf("%s minLength = %v, want 1", job.Parameters[i].Name, m)
		}
	}
	if len(job.Steps) == 0 {
		t.Fatal("the job has no step")
	}
	frame := job.Steps[len(job.Steps)-1]
	space := frame.ParameterSpace
	if space == nil || len(space.TaskParameterDefinitions) != 1 {
		t.Fatalf("frame step parameter space = %+v", space)
	}
	task := space.TaskParameterDefinitions[0]
	if task.Name != "Frame" || task.Type != TaskParameterInt || task.Range != "{{Param.Frames}}" || task.Chunks != nil {
		t.Fatalf("task parameter = %+v", task)
	}
}

func TestNewRenderJobEveryStepRunsTheLauncherWithAGracePeriod(t *testing.T) {
	job := NewRenderJob(teapotSpec(true, true))
	wantArgs := map[string]string{
		"CompileShaders": "launch shaders --bundle {{Param.BundleRoot}} --generated {{Param.GeneratedDir}} --openrender-home {{Param.OpenRenderHome}}",
		"BakeTextures":   "launch textures --bundle {{Param.BundleRoot}} --generated {{Param.GeneratedDir}} --openrender-home {{Param.OpenRenderHome}}",
		"Render": "launch render --bundle {{Param.BundleRoot}} --output {{Param.OutputDir}} --generated {{Param.GeneratedDir}} " +
			"--frame {{Task.Param.Frame}} --threads {{Param.ThreadsPerTask}} --openrender-home {{Param.OpenRenderHome}}",
	}
	if len(job.Steps) != 3 {
		t.Fatalf("%d steps, want 3", len(job.Steps))
	}
	for _, step := range job.Steps {
		run := step.Script.Actions.OnRun
		if run.Command != "orender-dispatch" {
			t.Errorf("%s: command = %q, want the bare name orender-dispatch", step.Name, run.Command)
		}
		if got := strings.Join(run.Args, " "); got != wantArgs[step.Name] {
			t.Errorf("%s: args = %q, want %q", step.Name, got, wantArgs[step.Name])
		}
		if run.Timeout != nil {
			t.Errorf("%s: has a timeout of %d seconds, want none", step.Name, *run.Timeout)
		}
		c := run.Cancelation
		if c == nil || c.Mode != CancelNotifyThenTerminate || c.NotifyPeriodInSeconds == nil || *c.NotifyPeriodInSeconds != 30 {
			t.Errorf("%s: cancelation = %+v, want NOTIFY_THEN_TERMINATE after 30 s", step.Name, c)
		}
		if step.Name != "Render" && step.ParameterSpace != nil {
			t.Errorf("%s: a pre-step has a parameter space", step.Name)
		}
	}
}

func TestNewRenderJobSurvivesAnEncodeAndDecode(t *testing.T) {
	job := NewRenderJob(teapotSpec(true, true))
	encoded, err := Encode(job)
	if err != nil {
		t.Fatalf("Encode error: %v", err)
	}
	again, err := Decode(encoded)
	if err != nil {
		t.Fatalf("Decode error: %v", err)
	}
	if !reflect.DeepEqual(again, job) {
		t.Fatal("the generated job changed in an encode and decode")
	}
}
