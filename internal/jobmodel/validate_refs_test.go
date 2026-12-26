package jobmodel

import (
	"reflect"
	"strings"
	"testing"
)

func TestValidateReferenceAndRangeFixtures(t *testing.T) {
	const run = ".script.actions.onRun"
	const frameRange = ".parameterSpace.taskParameterDefinitions"
	tests := []struct {
		file string
		want []string
	}{
		{"unknown-reference.json", want(
			"unknown-reference steps[0]"+run+".args[1]",
			"unknown-reference steps[1]"+run+".args[2]")},
		{"unknown-reference-command.json", want("unknown-reference steps[1]" + run + ".command")},
		{"prestep-task-reference.json", want("unknown-reference steps[0]" + run + ".args[1]")},
		{"reference-scope.json", want(
			"reference-scope name",
			"reference-scope steps[1]"+frameRange+"[0].range")},
		{"range.json", want(
			"range steps[1]"+frameRange+"[0].range",
			"range steps[1]"+frameRange+"[1].range",
			"range steps[1]"+frameRange+"[2].range")},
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

func TestValidateAValidParamRangePasses(t *testing.T) {
	// {{Param.Frames}} resolves to its default "1-10" and parses.
	if err := Validate(decodeFixture(t, "valid/render-only.json")); err != nil {
		t.Fatalf("Validate error: %v", err)
	}
}

func TestValidateRangeCases(t *testing.T) {
	tests := []struct {
		name   string
		frames *Value // the default of the Frames parameter; nil for none
		rng    string
		want   []string
	}{
		{"a literal single frame", nil, "5", nil},
		{"a literal list with steps", nil, "1-10:2,20,30-40:5", nil},
		{"a counted-down range", nil, "10-1:-3", nil},
		{"a literal that does not parse", nil, "1-", want("range steps[0].parameterSpace.taskParameterDefinitions[0].range")},
		{"an empty range", nil, "", want("range steps[0].parameterSpace.taskParameterDefinitions[0].range")},
		{"overlapping elements", nil, "1-5,3-8", want("range steps[0].parameterSpace.taskParameterDefinitions[0].range")},
		{"a parameter with a good default", valueOf(StringValue("1-3")), "{{Param.Frames}}", nil},
		{"a parameter with a bad default", valueOf(StringValue("x")), "{{Param.Frames}}", want("range steps[0].parameterSpace.taskParameterDefinitions[0].range")},
		{"a parameter with no default cannot be checked", nil, "{{Param.Frames}}", nil},
		{"RawParam is a parameter reference too", valueOf(StringValue("1-3")), "{{RawParam.Frames}}", nil},
		{"a reference inside a larger range", valueOf(StringValue("4")), "1-{{Param.Frames}}", nil},
		{"a reference to nothing", nil, "{{Param.Nowhere}}", want("unknown-reference steps[0].parameterSpace.taskParameterDefinitions[0].range")},
		{"a task parameter in a range", nil, "{{Task.Param.Frame}}", want("reference-scope steps[0].parameterSpace.taskParameterDefinitions[0].range")},
		{"a raw task parameter in a range", nil, "{{Task.RawParam.Frame}}", want("reference-scope steps[0].parameterSpace.taskParameterDefinitions[0].range")},
		{"a session value in a range", nil, "{{Session.WorkingDirectory}}", want("reference-scope steps[0].parameterSpace.taskParameterDefinitions[0].range")},
		{"an unclosed reference", nil, "{{Param.Frames", want("unknown-reference steps[0].parameterSpace.taskParameterDefinitions[0].range")},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			job := minimalJob()
			job.Steps[0].ParameterSpace.TaskParameterDefinitions[0].Range = tc.rng
			job.Parameters = []ParameterDefinition{{Name: "Frames", Type: ParameterString, Default: tc.frames}}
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

func TestValidateReferenceScopes(t *testing.T) {
	const run = "steps[0].script.actions.onRun"
	tests := []struct {
		name   string
		change func(*Job)
		want   []string
	}{
		{"Param and Task.Param in args", func(j *Job) {
			j.Steps[0].Script.Actions.OnRun.Args = []string{"{{Param.Frames}}", "{{Task.Param.Frame}}", "{{Task.RawParam.Frame}}", "{{RawParam.Frames}}"}
		}, nil},
		{"Session in args", func(j *Job) { j.Steps[0].Script.Actions.OnRun.Args = []string{"{{Session.WorkingDirectory}}"} }, nil},
		{"a task parameter that does not exist", func(j *Job) { j.Steps[0].Script.Actions.OnRun.Args = []string{"{{Task.Param.Tile}}"} },
			want("unknown-reference " + run + ".args[0]")},
		{"a parameter that does not exist, in the command", func(j *Job) { j.Steps[0].Script.Actions.OnRun.Command = "{{Param.Tool}}" },
			want("unknown-reference " + run + ".command")},
		{"a job name with a Param reference", func(j *Job) { j.Name = "job-{{Param.Frames}}" }, nil},
		{"a job name with a RawParam reference", func(j *Job) { j.Name = "job-{{RawParam.Frames}}" }, nil},
		{"a job name that names no parameter", func(j *Job) { j.Name = "job-{{Param.Nope}}" }, want("unknown-reference name")},
		{"a job name with a Session reference", func(j *Job) { j.Name = "job-{{Session.WorkingDirectory}}" }, want("reference-scope name")},
		{"a malformed reference in an argument", func(j *Job) { j.Steps[0].Script.Actions.OnRun.Args = []string{"{{ }}"} },
			want("unknown-reference " + run + ".args[0]")},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			job := minimalJob()
			job.Parameters = []ParameterDefinition{{Name: "Frames", Type: ParameterString, Default: valueOf(StringValue("1-3"))}}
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

func TestValidateReferenceMessagesNameTheReference(t *testing.T) {
	job := minimalJob()
	job.Steps[0].Script.Actions.OnRun.Args = []string{"{{Param.Nowhere}}"}
	violations := Violations(Validate(job))
	if len(violations) != 1 || !strings.Contains(violations[0].Message, "Nowhere") {
		t.Fatalf("violations = %+v", violations)
	}
}
