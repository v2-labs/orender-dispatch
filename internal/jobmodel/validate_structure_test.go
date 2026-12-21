package jobmodel

import (
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// violationSet returns the "rule path" of each violation in err, sorted, so a test compares the
// whole set without depending on the order Validate walked the template in.
func violationSet(err error) []string {
	var set []string
	for _, v := range Violations(err) {
		set = append(set, v.Rule+" "+v.Path)
	}
	sort.Strings(set)
	return set
}

func want(pairs ...string) []string {
	sort.Strings(pairs)
	return pairs
}

func TestValidateAcceptsTheValidTemplates(t *testing.T) {
	for _, file := range []string{"valid/render-prestep.json", "valid/render-only.json"} {
		t.Run(file, func(t *testing.T) {
			if err := Validate(decodeFixture(t, file)); err != nil {
				t.Fatalf("Validate error: %v", err)
			}
		})
	}
}

// Each expectation is hand-written from the fixture: the rule and the JSON path of every
// violation the template holds, and no other.
func TestValidateStructureFixtures(t *testing.T) {
	const run = ".script.actions.onRun"
	tests := []struct {
		file string
		want []string
	}{
		{"name.json", want("name name", "name steps[0].name", "name steps[1].name")},
		{"identifier.json", want(
			"identifier parameterDefinitions[1].name",
			"identifier parameterDefinitions[2].name",
			"identifier steps[1].parameterSpace.taskParameterDefinitions[1].name")},
		{"duplicate-step.json", want("duplicate-step steps[1].name")},
		{"duplicate-parameter.json", want("duplicate-parameter parameterDefinitions[1].name")},
		{"unknown-dependency.json", want(
			"unknown-dependency steps[1].dependencies[0].dependsOn",
			"unknown-dependency steps[1].dependencies[1].dependsOn")},
		{"cycle.json", want("dependency-cycle steps[0]")},
		{"no-script.json", want("no-script steps[0]"+run+".command", "no-script steps[1]"+run+".command")},
		{"path-default.json", want(
			"path-default parameterDefinitions[1].default",
			"path-default parameterDefinitions[2].default",
			"path-default parameterDefinitions[3].default")},
		{"type-mismatch.json", want(
			"type-mismatch parameterDefinitions[1].default",
			"type-mismatch parameterDefinitions[2].default",
			"type-mismatch parameterDefinitions[3].allowedValues[1]",
			"type-mismatch parameterDefinitions[4].minValue",
			"type-mismatch parameterDefinitions[5].minLength",
			"type-mismatch parameterDefinitions[6].objectType",
			"type-mismatch parameterDefinitions[7].dataFlow",
			"type-mismatch parameterDefinitions[8].maxValue",
			"type-mismatch parameterDefinitions[9].default")},
		{"limit.json", want(
			"limit description",
			"limit parameterDefinitions[1].minValue",
			"limit parameterDefinitions[2].minLength",
			"limit steps[0]"+run+".timeout")},
		{"frame-step.json", want("frame-step steps", "frame-step steps[1].parameterSpace")},
		{"frame-step-deps.json", want("frame-step steps[1].dependencies")},
		{"chunking.json", want(
			"chunking extensions[0]",
			"chunking steps[1].parameterSpace.taskParameterDefinitions[1].type")},
		{"unsupported.json", want(
			"unsupported extensions[0]",
			"unsupported parameterDefinitions[1].type",
			"unsupported parameterDefinitions[2].objectType",
			"unsupported parameterDefinitions[3].dataFlow",
			"unsupported steps[1].parameterSpace.taskParameterDefinitions[1].type")},
		{"cancelation.json", want(
			"cancelation steps[0]"+run+".cancelation.notifyPeriodInSeconds",
			"cancelation steps[1]"+run+".cancelation.notifyPeriodInSeconds",
			"cancelation steps[2]"+run+".cancelation.notifyPeriodInSeconds",
			"cancelation steps[3]"+run+".cancelation.mode")},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			err := Validate(decodeFixture(t, "invalid/"+tc.file))
			if err == nil {
				t.Fatalf("Validate returned no error, want %v", tc.want)
			}
			if got := violationSet(err); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("violations:\n got %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestValidateReturnsEveryViolationJoined(t *testing.T) {
	err := Validate(decodeFixture(t, "invalid/type-mismatch.json"))
	var first ValidationError
	if !errors.As(err, &first) {
		t.Fatalf("error %v holds no ValidationError", err)
	}
	if first.Rule == "" || first.Path == "" || first.Message == "" {
		t.Fatalf("a violation lacks a rule, a path or a message: %+v", first)
	}
	if n := len(Violations(err)); n != 9 {
		t.Fatalf("%d violations, want 9", n)
	}
	if text := err.Error(); !strings.Contains(text, "parameterDefinitions[1].default") || !strings.Contains(text, "parameterDefinitions[9].default") {
		t.Fatalf("the joined error does not show every path:\n%s", text)
	}
	if Violations(nil) != nil {
		t.Fatal("Violations(nil) is not nil")
	}
	if Violations(errors.New("plain")) != nil {
		t.Fatal("Violations of a plain error is not nil")
	}
}

func TestValidateTheCycleErrorListsTheCycle(t *testing.T) {
	violations := Violations(Validate(decodeFixture(t, "invalid/cycle.json")))
	if len(violations) != 1 {
		t.Fatalf("violations = %+v", violations)
	}
	if message := violations[0].Message; !strings.Contains(message, "A") || !strings.Contains(message, "B") || !strings.Contains(message, "->") {
		t.Fatalf("message %q does not list the cycle", message)
	}
}

// templateWith builds a one-pre-step, one-frame-step job and lets the case change it.
func templateWith(t *testing.T, change func(*Job)) Job {
	t.Helper()
	job := decodeFixture(t, "valid/render-prestep.json")
	change(&job)
	return job
}

func TestValidateBoundaryCases(t *testing.T) {
	period := func(n int) *int { return &n }
	tests := []struct {
		name   string
		change func(*Job)
		want   []string
	}{
		{"a job name of exactly 128 code points is allowed", func(j *Job) { j.Name = strings.Repeat("é", 128) }, nil},
		{"a job name of 129 code points is not", func(j *Job) { j.Name = strings.Repeat("é", 129) }, want("name name")},
		{"a step name of 64 code points is allowed", func(j *Job) {
			j.Steps[0].Name = strings.Repeat("s", 64)
			j.Steps[2].Dependencies[0].DependsOn = j.Steps[0].Name
		}, nil},
		{"a description of 2048 code points is allowed", func(j *Job) { d := strings.Repeat("é", 2048); j.Description = &d }, nil},
		{"zero steps", func(j *Job) { j.Steps = nil }, want("limit steps")},
		{"a present but empty dependency list", func(j *Job) { j.Steps[0].Dependencies = []Dependency{} }, want("limit steps[0].dependencies")},
		{"a negative timeout", func(j *Job) { n := -1; j.Steps[0].Script.Actions.OnRun.Timeout = &n }, want("limit steps[0].script.actions.onRun.timeout")},
		{"a positive timeout", func(j *Job) { n := 60; j.Steps[0].Script.Actions.OnRun.Timeout = &n }, nil},
		{"a notify period with TERMINATE", func(j *Job) {
			j.Steps[0].Script.Actions.OnRun.Cancelation = &Cancelation{Mode: CancelTerminate, NotifyPeriodInSeconds: period(30)}
		}, want("cancelation steps[0].script.actions.onRun.cancelation.notifyPeriodInSeconds")},
		{"TERMINATE with no period", func(j *Job) {
			j.Steps[0].Script.Actions.OnRun.Cancelation = &Cancelation{Mode: CancelTerminate}
		}, nil},
		{"a period of 1 and of 600", func(j *Job) {
			j.Steps[0].Script.Actions.OnRun.Cancelation.NotifyPeriodInSeconds = period(1)
			j.Steps[1].Script.Actions.OnRun.Cancelation.NotifyPeriodInSeconds = period(600)
		}, nil},
		{"a period of 601", func(j *Job) { j.Steps[0].Script.Actions.OnRun.Cancelation.NotifyPeriodInSeconds = period(601) },
			want("cancelation steps[0].script.actions.onRun.cancelation.notifyPeriodInSeconds")},
		{"a PATH default that is a drive letter", func(j *Job) { j.Parameters[1].Default = valueOf(StringValue(`C:\out`)) }, want("path-default parameterDefinitions[1].default")},
		{"a PATH default of a deep relative path", func(j *Job) { j.Parameters[1].Default = valueOf(StringValue("a/b/../c")) }, nil},
		{"a FLOAT parameter with a float default", func(j *Job) {
			j.Parameters = append(j.Parameters, ParameterDefinition{Name: "Gamma", Type: ParameterFloat, Default: valueOf(FloatValue(2.2)), MinValue: valueOf(FloatValue(0.1))})
		}, nil},
		{"more than 16 task parameters", func(j *Job) {
			space := j.Steps[2].ParameterSpace
			for i := 0; i < 16; i++ {
				space.TaskParameterDefinitions = append(space.TaskParameterDefinitions, TaskParameter{Name: "P" + strings.Repeat("x", i+1), Type: TaskParameterInt, Range: "1"})
			}
		}, want("limit steps[2].parameterSpace.taskParameterDefinitions")},
		{"more than 50 parameters", func(j *Job) {
			for i := 0; i < 45; i++ {
				j.Parameters = append(j.Parameters, ParameterDefinition{Name: "P" + strings.Repeat("y", i+1), Type: ParameterString})
			}
		}, want("limit parameterDefinitions")},
		{"a step that is not a frame step has a parameter space", func(j *Job) {
			j.Steps[0].ParameterSpace = &ParameterSpace{TaskParameterDefinitions: []TaskParameter{{Name: "Tile", Type: TaskParameterInt, Range: "1-2"}}}
		}, want("frame-step steps[0].parameterSpace")},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(templateWith(t, tc.change))
			if tc.want == nil {
				if err != nil {
					t.Fatalf("Validate error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate returned no error, want %v", tc.want)
			}
			if got := violationSet(err); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("violations:\n got %q\nwant %q", got, tc.want)
			}
		})
	}
}

// minimalJob is the smallest valid job: one frame step and no parameter.
func minimalJob() Job {
	return Job{
		SpecificationVersion: SpecificationVersion,
		Name:                 "minimal",
		Steps: []Step{{
			Name: "Render",
			ParameterSpace: &ParameterSpace{TaskParameterDefinitions: []TaskParameter{
				{Name: "Frame", Type: TaskParameterInt, Range: "1-3"}}},
			Script: StepScript{Actions: StepActions{OnRun: Action{Command: "orender-dispatch"}}},
		}},
	}
}

func TestValidateMinimalJobAndItsEmptyLists(t *testing.T) {
	tests := []struct {
		name   string
		change func(*Job)
		want   []string
	}{
		{"as it is", func(*Job) {}, nil},
		{"a job with no parameter list", func(j *Job) { j.Parameters = nil }, nil},
		{"a present but empty parameter list", func(j *Job) { j.Parameters = []ParameterDefinition{} }, want("limit parameterDefinitions")},
		{"no steps", func(j *Job) { j.Steps = nil }, want("limit steps")},
		{"an empty step list that is not nil", func(j *Job) { j.Steps = []Step{} }, want("limit steps")},
		{"no frame step", func(j *Job) { j.Steps[0].ParameterSpace = nil }, want("frame-step steps")},
		{"an empty parameter space", func(j *Job) { j.Steps[0].ParameterSpace.TaskParameterDefinitions = nil },
			want("limit steps[0].parameterSpace.taskParameterDefinitions", "frame-step steps[0].parameterSpace", "frame-step steps")},
		{"a wrong specification version", func(j *Job) { j.SpecificationVersion = "jobtemplate-2024-01" }, want("unsupported specificationVersion")},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			job := minimalJob()
			tc.change(&job)
			err := Validate(job)
			if tc.want == nil {
				if err != nil {
					t.Fatalf("Validate error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate returned no error, want %v", tc.want)
			}
			if got := violationSet(err); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("violations:\n got %q\nwant %q", got, tc.want)
			}
		})
	}
}
