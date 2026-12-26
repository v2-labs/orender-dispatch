package jobmodel

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	if len(data) == 0 {
		t.Fatalf("fixture %s is empty", name)
	}
	return data
}

func decodeFixture(t *testing.T, name string) Job {
	t.Helper()
	job, err := Decode(readFixture(t, name))
	if err != nil {
		t.Fatalf("Decode(%s) error: %v", name, err)
	}
	return job
}

func TestDecodeValidTemplates(t *testing.T) {
	tests := []struct {
		file  string
		steps []string
	}{
		{"valid/render-prestep.json", []string{"CompileShaders", "BakeTextures", "Render"}},
		{"valid/render-only.json", []string{"Render"}},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.file, func(t *testing.T) {
			job := decodeFixture(t, tc.file)
			if job.SpecificationVersion != "jobtemplate-2023-09" || job.Name != "teapot" {
				t.Fatalf("version %q name %q", job.SpecificationVersion, job.Name)
			}
			var names []string
			for _, step := range job.Steps {
				names = append(names, step.Name)
			}
			if !reflect.DeepEqual(names, tc.steps) {
				t.Fatalf("steps = %v, want %v", names, tc.steps)
			}
			if len(job.Parameters) != 6 {
				t.Fatalf("%d parameters, want 6", len(job.Parameters))
			}
		})
	}
}

func TestDecodeKeepsTheFieldsOfTheGeneratedTemplate(t *testing.T) {
	job := decodeFixture(t, "valid/render-prestep.json")
	threads := job.Parameters[4]
	if threads.Name != "ThreadsPerTask" || threads.Type != ParameterInt ||
		threads.Default == nil || *threads.Default != IntValue(2) ||
		threads.MinValue == nil || *threads.MinValue != IntValue(1) {
		t.Fatalf("ThreadsPerTask = %+v", threads)
	}
	root := job.Parameters[0]
	if root.ObjectType == nil || *root.ObjectType != ObjectDirectory || root.DataFlow == nil || *root.DataFlow != DataFlowIn {
		t.Fatalf("BundleRoot = %+v", root)
	}
	frames := job.Parameters[3]
	if frames.MinLength == nil || *frames.MinLength != 1 || frames.Default == nil || *frames.Default != StringValue("1-10") {
		t.Fatalf("Frames = %+v", frames)
	}
	render := job.Steps[2]
	if len(render.Dependencies) != 2 || render.Dependencies[1].DependsOn != "BakeTextures" {
		t.Fatalf("dependencies = %+v", render.Dependencies)
	}
	space := render.ParameterSpace
	if space == nil || len(space.TaskParameterDefinitions) != 1 {
		t.Fatalf("parameter space = %+v", space)
	}
	if tp := space.TaskParameterDefinitions[0]; tp.Name != "Frame" || tp.Type != TaskParameterInt || tp.Range != "{{Param.Frames}}" || tp.Chunks != nil {
		t.Fatalf("task parameter = %+v", tp)
	}
	run := render.Script.Actions.OnRun
	if run.Command != "orender-dispatch" || len(run.Args) != 14 || run.Args[0] != "launch" ||
		run.Cancelation == nil || run.Cancelation.Mode != CancelNotifyThenTerminate ||
		run.Cancelation.NotifyPeriodInSeconds == nil || *run.Cancelation.NotifyPeriodInSeconds != 30 {
		t.Fatalf("onRun = %+v", run)
	}
	if run.Timeout != nil {
		t.Fatalf("a template with no timeout decoded one: %v", *run.Timeout)
	}
}

func TestRoundTrip(t *testing.T) {
	for _, file := range []string{"valid/render-prestep.json", "valid/render-only.json"} {
		t.Run(file, func(t *testing.T) {
			job := decodeFixture(t, file)
			encoded, err := Encode(job)
			if err != nil {
				t.Fatalf("Encode error: %v", err)
			}
			if !strings.Contains(string(encoded), `"specificationVersion": "jobtemplate-2023-09"`) {
				t.Fatalf("encoded template lacks its version:\n%s", encoded)
			}
			again, err := Decode(encoded)
			if err != nil {
				t.Fatalf("Decode(Encode(job)) error: %v", err)
			}
			if !reflect.DeepEqual(again, job) {
				t.Fatalf("round trip changed the job:\n got %+v\nwant %+v", again, job)
			}
		})
	}
}

func TestRoundTripOfEveryOptionalFeature(t *testing.T) {
	source := `{
	  "specificationVersion": "jobtemplate-2023-09",
	  "name": "x",
	  "description": "d",
	  "extensions": ["TASK_CHUNKING"],
	  "parameterDefinitions": [
	    {"name": "I", "type": "INT", "description": "n", "default": 3, "allowedValues": [1, 3], "minValue": 1, "maxValue": 9},
	    {"name": "F", "type": "FLOAT", "default": 0.5, "minValue": 0.25},
	    {"name": "S", "type": "STRING", "default": "a", "allowedValues": ["a", "b"], "minLength": 1, "maxLength": 4},
	    {"name": "P", "type": "PATH", "default": "out", "objectType": "FILE", "dataFlow": "INOUT"}
	  ],
	  "jobEnvironments": [{"name": "E", "variables": {"B": "2", "A": "1"}, "script": {"actions": {"onEnter": {"command": "c"}, "onExit": {"command": "d", "args": ["x"]}}}}],
	  "steps": [{
	    "name": "s", "description": "step",
	    "dependencies": [{"dependsOn": "t"}],
	    "parameterSpace": {"taskParameterDefinitions": [{"name": "C", "type": "CHUNK[INT]", "range": "1-3", "chunks": {"defaultTaskCount": 2}}]},
	    "script": {"actions": {"onRun": {"command": "c", "args": ["a", "b"], "timeout": 60, "cancelation": {"mode": "TERMINATE"}}}},
	    "stepEnvironments": [{"name": "SE", "variables": {"K": "v"}}],
	    "hostRequirements": {"amounts": [{"name": "amount.worker.vcpu", "min": 4}], "attributes": [{"name": "attr.worker.os.family", "anyOf": ["linux"]}]}
	  }]
	}`
	job, err := Decode([]byte(source))
	if err != nil {
		t.Fatalf("Decode error: %v", err)
	}
	if job.Description == nil || len(job.Extensions) != 1 || len(job.JobEnvironments) != 1 || job.Steps[0].HostRequirements == nil {
		t.Fatalf("optional fields were lost: %+v", job)
	}
	if string(job.Steps[0].ParameterSpace.TaskParameterDefinitions[0].Chunks) == "" {
		t.Fatal("the chunks object was lost")
	}
	encoded, err := Encode(job)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Decode(encoded)
	if err != nil {
		t.Fatalf("Decode(Encode(job)) error: %v", err)
	}
	if !reflect.DeepEqual(again, job) {
		t.Fatalf("round trip changed the job:\n got %+v\nwant %+v", again, job)
	}
}

func TestEncodeWritesAbsentOptionalFieldsAsAbsent(t *testing.T) {
	encoded, err := Encode(decodeFixture(t, "valid/render-only.json"))
	if err != nil {
		t.Fatalf("Encode error: %v", err)
	}
	var generic map[string]any
	if err := json.Unmarshal(encoded, &generic); err != nil || len(generic) == 0 {
		t.Fatalf("encoded template does not parse: %v", err)
	}
	for _, key := range []string{"description", "extensions", "jobEnvironments", "$schema"} {
		if _, present := generic[key]; present {
			t.Errorf("the job has %q although it has none", key)
		}
	}
	steps := generic["steps"].([]any)
	step := steps[0].(map[string]any)
	for _, key := range []string{"description", "dependencies", "stepEnvironments", "hostRequirements"} {
		if _, present := step[key]; present {
			t.Errorf("the step has %q although it has none", key)
		}
	}
	run := step["script"].(map[string]any)["actions"].(map[string]any)["onRun"].(map[string]any)
	if _, present := run["timeout"]; present {
		t.Error("onRun has a timeout although it has none")
	}
}

func TestDecodeAcceptsAndDropsSchema(t *testing.T) {
	plain := readFixture(t, "valid/render-only.json")
	var generic map[string]json.RawMessage
	if err := json.Unmarshal(plain, &generic); err != nil {
		t.Fatal(err)
	}
	generic["$schema"] = json.RawMessage(`"https://example.invalid/jobtemplate-2023-09.json"`)
	withSchema, err := json.Marshal(generic)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Decode(withSchema)
	if err != nil {
		t.Fatalf("Decode error: %v", err)
	}
	if want := decodeFixture(t, "valid/render-only.json"); !reflect.DeepEqual(got, want) {
		t.Fatalf("$schema changed the job")
	}
	encoded, err := Encode(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "$schema") {
		t.Fatal("$schema was written back")
	}
}

func TestDecodeINTValuesFromNumbersAndIntegerStrings(t *testing.T) {
	source := `{"specificationVersion":"jobtemplate-2023-09","name":"x","parameterDefinitions":[
	  {"name":"A","type":"INT","default":"5","allowedValues":[1,"2",3],"minValue":"1","maxValue":10},
	  {"name":"B","type":"FLOAT","default":2,"minValue":"0.5"}
	],"steps":[{"name":"s","script":{"actions":{"onRun":{"command":"c"}}}}]}`
	job, err := Decode([]byte(source))
	if err != nil {
		t.Fatalf("Decode error: %v", err)
	}
	a, b := job.Parameters[0], job.Parameters[1]
	if *a.Default != IntValue(5) || *a.MinValue != IntValue(1) || *a.MaxValue != IntValue(10) {
		t.Errorf("A = %+v %+v %+v", *a.Default, *a.MinValue, *a.MaxValue)
	}
	if want := []Value{IntValue(1), IntValue(2), IntValue(3)}; !reflect.DeepEqual(a.AllowedValues, want) {
		t.Errorf("allowed values = %+v, want %+v", a.AllowedValues, want)
	}
	if *b.Default != FloatValue(2) || *b.MinValue != FloatValue(0.5) {
		t.Errorf("B = %+v %+v", *b.Default, *b.MinValue)
	}
}

func TestDecodeKeepsAWrongTypedValueForValidateToReport(t *testing.T) {
	source := `{"specificationVersion":"jobtemplate-2023-09","name":"x","parameterDefinitions":[
	  {"name":"A","type":"INT","default":"abc"}],"steps":[{"name":"s","script":{"actions":{"onRun":{"command":"c"}}}}]}`
	job, err := Decode([]byte(source))
	if err != nil {
		t.Fatalf("Decode error: %v", err)
	}
	if got := *job.Parameters[0].Default; got != StringValue("abc") {
		t.Fatalf("default = %+v, want the string it was written as", got)
	}
}

func TestDecodeErrorsNameTheJSONPath(t *testing.T) {
	step := `{"name":"s","script":{"actions":{"onRun":{"command":"c"}}}}`
	tests := []struct {
		name string
		json string
		path string
	}{
		{"unknown top-level field", `{"specificationVersion":"jobtemplate-2023-09","name":"x","bogus":1,"steps":[` + step + `]}`, "bogus"},
		{"unknown step field", `{"specificationVersion":"jobtemplate-2023-09","name":"x","steps":[` + step + `,{"name":"t","embeddedFiles":[],"script":{}}]}`, "steps[1].embeddedFiles"},
		{"unknown nested field", `{"specificationVersion":"jobtemplate-2023-09","name":"x","steps":[{"name":"s","script":{"actions":{"onRun":{"command":"c","shell":"sh"}}}}]}`, "steps[0].script.actions.onRun.shell"},
		{"userInterface is not supported", `{"specificationVersion":"jobtemplate-2023-09","name":"x","parameterDefinitions":[{"name":"A","type":"STRING","userInterface":{}}],"steps":[` + step + `]}`, "parameterDefinitions[0].userInterface"},
		{"a number where a string belongs", `{"specificationVersion":"jobtemplate-2023-09","name":5,"steps":[` + step + `]}`, "name"},
		{"a string where an array belongs", `{"specificationVersion":"jobtemplate-2023-09","name":"x","steps":"s"}`, "steps"},
		{"a range that is a list", `{"specificationVersion":"jobtemplate-2023-09","name":"x","steps":[{"name":"s","parameterSpace":{"taskParameterDefinitions":[{"name":"Frame","type":"INT","range":[1,2]}]},"script":{"actions":{"onRun":{"command":"c"}}}}]}`, "steps[0].parameterSpace.taskParameterDefinitions[0].range"},
		{"a timeout that is not an integer", `{"specificationVersion":"jobtemplate-2023-09","name":"x","steps":[{"name":"s","script":{"actions":{"onRun":{"command":"c","timeout":1.5}}}}]}`, "steps[0].script.actions.onRun.timeout"},
		{"a value that is neither a number nor a string", `{"specificationVersion":"jobtemplate-2023-09","name":"x","parameterDefinitions":[{"name":"A","type":"INT","default":true}],"steps":[` + step + `]}`, "parameterDefinitions[0].default"},
		{"another specification version", `{"specificationVersion":"jobtemplate-2024-01","name":"x","steps":[` + step + `]}`, "specificationVersion"},
		{"no specification version", `{"name":"x","steps":[` + step + `]}`, "specificationVersion"},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			job, err := Decode([]byte(tc.json))
			if err == nil {
				t.Fatalf("Decode = %+v, want an error", job)
			}
			if !strings.Contains(err.Error(), tc.path) {
				t.Fatalf("error %q does not name the path %q", err, tc.path)
			}
		})
	}
}

func TestDecodeRejectsWhatIsNotATemplate(t *testing.T) {
	for _, source := range []string{"", "not json", "[]", `"text"`, "null", `{"a":1} trailing`} {
		if job, err := Decode([]byte(source)); err == nil {
			t.Errorf("Decode(%q) = %+v, want an error", source, job)
		}
	}
}
