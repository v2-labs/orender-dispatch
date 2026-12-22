package runner

import (
	"errors"
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/jobmodel"
)

// testJob is the generated template of a bundle with both pre-steps.
func testJob() jobmodel.Job {
	return jobmodel.NewRenderJob(jobmodel.RenderJobSpec{Name: "shot", Frames: "1-9:2", ThreadsPerTask: 2, WithShaders: true, WithTextures: true})
}

// prefixMapper stands in for the rules of US7: it prefixes every path it maps.
type prefixMapper struct{ calls []string }

func (m *prefixMapper) Map(path string) string {
	m.calls = append(m.calls, path)
	return "/mapped" + path
}

func newTestParams(t *testing.T, file map[string]jobmodel.Value, overrides map[string]string, mapper PathMapper) *Params {
	t.Helper()
	p, err := NewParams(ParamInput{Job: testJob(), File: file, Overrides: overrides, BundleRoot: "/work/my bundle é", Mapper: mapper})
	if err != nil {
		t.Fatalf("NewParams: %v", err)
	}
	return p
}

func TestEffectiveValuePrecedence(t *testing.T) {
	tests := []struct {
		name      string
		file      map[string]jobmodel.Value
		overrides map[string]string
		param     string
		want      string
	}{
		{"the template default", nil, nil, "Frames", "1-9:2"},
		{"parameter_values.json over the default", map[string]jobmodel.Value{"Frames": jobmodel.StringValue("1-3")}, nil, "Frames", "1-3"},
		{"--param over parameter_values.json", map[string]jobmodel.Value{"Frames": jobmodel.StringValue("1-3")}, map[string]string{"Frames": "5"}, "Frames", "5"},
		{"an integer from the file", map[string]jobmodel.Value{"ThreadsPerTask": jobmodel.IntValue(4)}, nil, "ThreadsPerTask", "4"},
		{"an integer given as text", nil, map[string]string{"ThreadsPerTask": "3"}, "ThreadsPerTask", "3"},
		{"the default of an untouched parameter", map[string]jobmodel.Value{"Frames": jobmodel.StringValue("1-3")}, nil, "OpenRenderHome", "auto"},
	}
	if len(tests) == 0 {
		t.Fatal("no cases")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := newTestParams(t, tc.file, tc.overrides, nil).Raw(tc.param)
			if !ok || got != tc.want {
				t.Errorf("Raw(%s) = %q, %v, want %q", tc.param, got, ok, tc.want)
			}
		})
	}
}

func TestOverridesAreCheckedAgainstTheirDefinition(t *testing.T) {
	tests := []struct {
		name      string
		overrides map[string]string
		wantIn    string
	}{
		{"an unknown name", map[string]string{"Nope": "1"}, "Nope"},
		{"a non-integer for an INT", map[string]string{"ThreadsPerTask": "two"}, "ThreadsPerTask"},
		{"an INT below its minimum", map[string]string{"ThreadsPerTask": "0"}, "minimum"},
		{"an empty STRING below its minimum length", map[string]string{"Frames": ""}, "length"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewParams(ParamInput{Job: testJob(), Overrides: tc.overrides, BundleRoot: "/b"})
			if !errors.Is(err, ErrParam) || !strings.Contains(err.Error(), tc.wantIn) {
				t.Errorf("NewParams = %v, want an ErrParam mentioning %q", err, tc.wantIn)
			}
		})
	}
	allowed := testJob()
	allowed.Parameters = append(allowed.Parameters,
		jobmodel.ParameterDefinition{Name: "Mode", Type: jobmodel.ParameterString, AllowedValues: []jobmodel.Value{jobmodel.StringValue("fast"), jobmodel.StringValue("full")}, Default: valuePtr(jobmodel.StringValue("fast"))},
		jobmodel.ParameterDefinition{Name: "Gain", Type: jobmodel.ParameterFloat, MinValue: valuePtr(jobmodel.FloatValue(0.5)), MaxValue: valuePtr(jobmodel.FloatValue(2)), Default: valuePtr(jobmodel.FloatValue(1))},
		jobmodel.ParameterDefinition{Name: "Tag", Type: jobmodel.ParameterString, MaxLength: intPtr(3), Default: valuePtr(jobmodel.StringValue("abc"))},
	)
	extra := []struct {
		name      string
		overrides map[string]string
		ok        bool
	}{
		{"an allowed value", map[string]string{"Mode": "full"}, true},
		{"a value that is not allowed", map[string]string{"Mode": "slow"}, false},
		{"a float inside its bounds", map[string]string{"Gain": "1.5"}, true},
		{"a float above its maximum", map[string]string{"Gain": "2.5"}, false},
		{"a float below its minimum", map[string]string{"Gain": "0.1"}, false},
		{"a string at its maximum length (code points)", map[string]string{"Tag": "éé😀"}, true},
		{"a string over its maximum length", map[string]string{"Tag": "abcd"}, false},
	}
	for _, tc := range extra {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewParams(ParamInput{Job: allowed, Overrides: tc.overrides, BundleRoot: "/b"})
			if (err == nil) != tc.ok || (err != nil && !errors.Is(err, ErrParam)) {
				t.Errorf("NewParams(%v) = %v, want ok=%v", tc.overrides, err, tc.ok)
			}
		})
	}
}

func valuePtr(v jobmodel.Value) *jobmodel.Value { return &v }
func intPtr(n int) *int                         { return &n }

func TestRelativePathValuesAreJoinedWithTheBundleAndCleaned(t *testing.T) {
	tests := []struct {
		name, param string
		overrides   map[string]string
		want        string
	}{
		{"the bundle root default", "BundleRoot", nil, "/work/my bundle é"},
		{"the output default", "OutputDir", nil, "/work/my bundle é/output"},
		{"a relative override is cleaned", "GeneratedDir", map[string]string{"GeneratedDir": "gen/./sub/../x/"}, "/work/my bundle é/gen/x"},
		{"an absolute override stays", "OutputDir", map[string]string{"OutputDir": "/elsewhere/out"}, "/elsewhere/out"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := newTestParams(t, nil, tc.overrides, nil).Raw(tc.param)
			if !ok || got != tc.want {
				t.Errorf("Raw(%s) = %q, want %q", tc.param, got, tc.want)
			}
		})
	}
}

func TestFormatStringsInAnActionAreResolved(t *testing.T) {
	job := testJob()
	render := job.Steps[len(job.Steps)-1].Script.Actions.OnRun
	mapper := &prefixMapper{}
	p := newTestParams(t, nil, map[string]string{"ThreadsPerTask": "3"}, mapper)
	argv, err := p.ResolveAction(render, map[string]int{"Frame": 7})
	if err != nil {
		t.Fatalf("ResolveAction: %v", err)
	}
	want := []string{"orender-dispatch", "launch", "render", "--bundle", "/mapped/work/my bundle é",
		"--output", "/mapped/work/my bundle é/output", "--generated", "/mapped/work/my bundle é/generated",
		"--frame", "7", "--threads", "3", "--openrender-home", "auto"}
	if strings.Join(argv, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("argv = %q\nwant   %q", argv, want)
	}
	if len(mapper.calls) != 3 {
		t.Errorf("the mapper saw %q, want exactly the three PATH parameters", mapper.calls)
	}
}

func TestRawParamIsNeverMappedAndStringsAreNotMapped(t *testing.T) {
	mapper := &prefixMapper{}
	p := newTestParams(t, nil, nil, mapper)
	got, err := p.Resolve("{{RawParam.BundleRoot}}|{{Param.BundleRoot}}|{{Param.Frames}}|{{RawParam.OpenRenderHome}}|{{Task.RawParam.Frame}}|{{Task.Param.Frame}}", map[string]int{"Frame": 4})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := "/work/my bundle é|/mapped/work/my bundle é|1-9:2|auto|4|4"
	if got != want {
		t.Errorf("Resolve = %q, want %q", got, want)
	}
	if len(mapper.calls) != 1 {
		t.Errorf("the mapper saw %q, want only Param.BundleRoot", mapper.calls)
	}
}

func TestResolveRefusesWhatItCannotResolve(t *testing.T) {
	p := newTestParams(t, nil, nil, nil)
	for _, text := range []string{"{{Param.Nope}}", "{{Task.Param.Frame}}", "{{Session.WorkingDirectory}}", "{{Param.Frames"} {
		if got, err := p.Resolve(text, nil); err == nil {
			t.Errorf("Resolve(%q) = %q, want an error", text, got)
		}
	}
}

func TestTheDefaultMapperIsTheIdentity(t *testing.T) {
	got, err := newTestParams(t, nil, nil, nil).Resolve("{{Param.OutputDir}}", nil)
	if err != nil || got != "/work/my bundle é/output" {
		t.Errorf("Resolve = %q, %v", got, err)
	}
}
