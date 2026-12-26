package jobmodel

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// The rule ids below are written as the strings of contracts/template-subset.md, never taken
// from the package, so that a renamed constant cannot hide a changed contract.

// addAdapterContent adds what a farm adapter may add (FR-010) to a generated job, through the
// exported types only. It is the content of testdata/valid/adapter-additions.json.
func addAdapterContent(job *Job) {
	job.JobEnvironments = []Environment{
		{
			Name:        "QueueEnv",
			Description: stringPointer("set by the farm adapter"),
			Variables:   map[string]string{"ORENDER_FARM": "deadline", "_X1": "1"},
		},
		{
			Name: "Setup",
			Script: &EnvironmentScript{Actions: EnvironmentActions{
				OnEnter: &Action{Command: "setup-worker", Args: []string{"--fast"}},
				OnExit:  &Action{Command: "teardown-worker"},
			}},
		},
	}
	job.Steps[0].StepEnvironments = []Environment{{
		Name:      "ShaderEnv",
		Variables: map[string]string{"SHADERS_INCLUDE": "shaders"},
		Script:    &EnvironmentScript{Actions: EnvironmentActions{OnEnter: &Action{Command: "prepare"}}},
	}}
	job.Steps[0].HostRequirements = &HostRequirements{
		Amounts: []AmountRequirement{
			{Name: "amount.worker.vcpu", Min: floatPointer(4), Max: floatPointer(32)},
			{Name: "amount.worker.memory", Min: floatPointer(8192)},
		},
		Attributes: []AttributeRequirement{
			{Name: "attr.worker.os.family", AnyOf: []string{"linux", "macos"}},
			{Name: "attr.worker.cpu.arch", AllOf: []string{"x86_64"}},
		},
	}
	job.Steps[2].HostRequirements = &HostRequirements{
		Amounts: []AmountRequirement{{Name: "acme:amount.gpu.count", Max: floatPointer(2)}},
	}
}

func stringPointer(s string) *string  { return &s }
func floatPointer(f float64) *float64 { return &f }

func TestAdapterAdditionsValidateAndRoundTrip(t *testing.T) {
	built := NewRenderJob(teapotSpec(true, true))
	addAdapterContent(&built)
	fromFile := decodeFixture(t, "valid/adapter-additions.json")
	if !reflect.DeepEqual(built, fromFile) {
		t.Fatalf("the job built through the types differs from valid/adapter-additions.json:\n got %+v\nwant %+v", built, fromFile)
	}
	if len(built.JobEnvironments) == 0 || built.Steps[0].HostRequirements == nil {
		t.Fatal("the adapter content was not added: the test would pass on a job with none")
	}
	for name, job := range map[string]Job{"built through the types": built, "decoded from the file": fromFile} {
		t.Run(name, func(t *testing.T) {
			if err := Validate(job); err != nil {
				t.Fatalf("Validate error: %v", err)
			}
			encoded, err := Encode(job)
			if err != nil {
				t.Fatalf("Encode error: %v", err)
			}
			again, err := Decode(encoded)
			if err != nil {
				t.Fatalf("Decode(Encode(job)) error: %v", err)
			}
			if !reflect.DeepEqual(again, job) {
				t.Fatalf("round trip changed the job:\n got %+v\nwant %+v", again, job)
			}
			if err := Validate(again); err != nil {
				t.Fatalf("Validate after the round trip: %v", err)
			}
		})
	}
}

// Each expectation is hand-written from the fixture: the rule and the JSON path of every
// violation it holds, and no other.
func TestValidateAdapterFixtures(t *testing.T) {
	const hr = "steps[0].hostRequirements"
	tests := []struct {
		file string
		want []string
	}{
		{"environment.json", want(
			"environment jobEnvironments[1].name",
			"environment jobEnvironments[2]",
			"environment jobEnvironments[3].variables.1BAD",
			"environment jobEnvironments[3].variables.has-dash",
			"environment steps[0].stepEnvironments[0].name",
			"environment steps[1].stepEnvironments[0].name",
			"environment steps[1].stepEnvironments[2].name")},
		{"host-requirement.json", want(
			"host-requirement "+hr+".amounts[1].name",
			"host-requirement "+hr+".amounts[3].min",
			"host-requirement "+hr+".amounts[4]",
			"host-requirement "+hr+".amounts[5].name",
			"host-requirement "+hr+".amounts[6].max",
			"host-requirement "+hr+".attributes[1].name",
			"host-requirement "+hr+".attributes[2]",
			"host-requirement "+hr+".attributes[3].anyOf[0]",
			"host-requirement "+hr+".attributes[4].name",
			"host-requirement "+hr+".attributes[5].anyOf[0]",
			"host-requirement steps[1].hostRequirements")},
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
			for _, v := range Violations(err) {
				if v.Message == "" {
					t.Fatalf("a violation has no message: %+v", v)
				}
			}
		})
	}
}

func TestValidateAdapterBoundaryCases(t *testing.T) {
	longName := strings.Repeat("V", 256)
	tooLongName := strings.Repeat("V", 257)
	manyAmounts := func(n int) []AmountRequirement {
		amounts := make([]AmountRequirement, n)
		for i := range amounts {
			amounts[i] = AmountRequirement{Name: fmt.Sprintf("amount.worker.a%d", i), Min: floatPointer(1)}
		}
		return amounts
	}
	manyValues := func(n int) []string {
		values := make([]string, n)
		for i := range values {
			values[i] = "v"
		}
		return values
	}
	manyAttributes := func(n int) []AttributeRequirement {
		attributes := make([]AttributeRequirement, n)
		for i := range attributes {
			attributes[i] = AttributeRequirement{Name: fmt.Sprintf("attr.worker.a%d", i), AnyOf: []string{"linux"}}
		}
		return attributes
	}
	vars := func(kv ...string) map[string]string {
		m := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	tests := []struct {
		name   string
		change func(*Job)
		want   []string
	}{
		{"a variable name of 256 characters", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: "E", Variables: vars(longName, "1")}}
		}, nil},
		{"a variable name of 257 characters", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: "E", Variables: vars(tooLongName, "1")}}
		}, want("environment jobEnvironments[0].variables." + tooLongName)},
		{"an empty variable name", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: "E", Variables: vars("", "1")}}
		}, want("environment jobEnvironments[0].variables.")},
		{"an environment name of 64 characters", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: strings.Repeat("e", 64), Variables: vars("A", "1")}}
		}, nil},
		{"an environment name of 65 characters", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: strings.Repeat("e", 65), Variables: vars("A", "1")}}
		}, want("environment jobEnvironments[0].name")},
		{"an environment name with a control character", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: "bad\x07name", Variables: vars("A", "1")}}
		}, want("environment jobEnvironments[0].name")},
		{"an environment with a script and no variables", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: "E", Script: &EnvironmentScript{Actions: EnvironmentActions{OnExit: &Action{Command: "c"}}}}}
		}, nil},
		{"an environment with variables and no script", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: "E", Variables: vars("A", "1")}}
		}, nil},
		{"an environment with an empty variables map and no script", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: "E", Variables: map[string]string{}}}
		}, want("environment jobEnvironments[0]")},
		{"a step environment named like a job environment", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: "E", Variables: vars("A", "1")}}
			j.Steps[0].StepEnvironments = []Environment{{Name: "E", Variables: vars("A", "1")}}
		}, want("environment steps[0].stepEnvironments[0].name")},
		// OpenJD 2023-09 section 4: different steps may reuse a step environment name.
		{"two steps with a step environment of one name", func(j *Job) {
			j.Steps[0].StepEnvironments = []Environment{{Name: "E", Variables: vars("A", "1")}}
			j.Steps[1].StepEnvironments = []Environment{{Name: "E", Variables: vars("A", "1")}}
		}, nil},
		{"two step environments of one name in one step", func(j *Job) {
			j.Steps[0].StepEnvironments = []Environment{{Name: "E", Variables: vars("A", "1")}, {Name: "E", Variables: vars("A", "1")}}
		}, want("environment steps[0].stepEnvironments[1].name")},
		{"a name used by a job environment and by another step's environment", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: "E", Variables: vars("A", "1")}}
			j.Steps[1].StepEnvironments = []Environment{{Name: "E", Variables: vars("A", "1")}}
		}, want("environment steps[1].stepEnvironments[0].name")},
		{"two job environments of one name", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: "E", Variables: vars("A", "1")}, {Name: "E", Variables: vars("A", "1")}}
		}, want("environment jobEnvironments[1].name")},
		{"a variable value of 2048 characters", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: "E", Variables: vars("A", strings.Repeat("é", 2048))}}
		}, nil},
		{"a variable value of 2049 characters", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: "E", Variables: vars("A", strings.Repeat("é", 2049))}}
		}, want("environment jobEnvironments[0].variables.A")},
		{"an empty variable value", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: "E", Variables: vars("A", "")}}
		}, nil},
		{"two environments of different names", func(j *Job) {
			j.JobEnvironments = []Environment{{Name: "E", Variables: vars("A", "1")}, {Name: "F", Variables: vars("A", "1")}}
		}, nil},
		{"50 host requirements together", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: manyAmounts(30), Attributes: manyAttributes(20)}
		}, nil},
		{"51 host requirements together", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: manyAmounts(30), Attributes: manyAttributes(21)}
		}, want("host-requirement steps[1].hostRequirements")},
		{"51 amounts alone", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: manyAmounts(51)}
		}, want("host-requirement steps[1].hostRequirements")},
		{"hostRequirements with neither amounts nor attributes", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{}
		}, want("host-requirement steps[1].hostRequirements")},
		{"an amount with max below min", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: []AmountRequirement{{Name: "amount.worker.vcpu", Min: floatPointer(8), Max: floatPointer(4)}}}
		}, nil},
		{"an amount with a min of 0", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: []AmountRequirement{{Name: "amount.worker.vcpu", Min: floatPointer(0)}}}
		}, nil},
		{"an amount with a max of 0", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: []AmountRequirement{{Name: "amount.worker.vcpu", Max: floatPointer(0)}}}
		}, want("host-requirement steps[1].hostRequirements.amounts[0].max")},
		{"an amount with a max of 0 and a valid min", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: []AmountRequirement{{Name: "amount.worker.vcpu", Min: floatPointer(0), Max: floatPointer(0)}}}
		}, want("host-requirement steps[1].hostRequirements.amounts[0].max")},
		{"an amount name of 100 characters", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: []AmountRequirement{{Name: "amount." + strings.Repeat("a", 93), Min: floatPointer(1)}}}
		}, nil},
		{"an amount name of 101 characters", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: []AmountRequirement{{Name: "amount." + strings.Repeat("a", 94), Min: floatPointer(1)}}}
		}, want("host-requirement steps[1].hostRequirements.amounts[0].name")},
		{"a vendor prefix with a hyphen", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: []AmountRequirement{{Name: "ac-me:amount.gpu", Min: floatPointer(1)}}}
		}, want("host-requirement steps[1].hostRequirements.amounts[0].name")},
		{"a vendor prefix that is an identifier", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: []AmountRequirement{{Name: "_ac_me1:amount.gpu.count_2", Min: floatPointer(1)}}}
		}, nil},
		{"two amounts of one name, compared without case", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: []AmountRequirement{
				{Name: "amount.worker.vcpu", Min: floatPointer(1)}, {Name: "amount.Worker.VCPU", Min: floatPointer(1)}}}
		}, want("host-requirement steps[1].hostRequirements.amounts[1].name")},
		{"an amount and an attribute of one suffix", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{
				Amounts:    []AmountRequirement{{Name: "amount.worker.x", Min: floatPointer(1)}},
				Attributes: []AttributeRequirement{{Name: "attr.worker.x", AnyOf: []string{"a"}}}}
		}, nil},
		{"an anyOf of 50 values", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Attributes: []AttributeRequirement{{Name: "attr.worker.custom", AnyOf: manyValues(50)}}}
		}, nil},
		{"an anyOf of 51 values", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Attributes: []AttributeRequirement{{Name: "attr.worker.custom", AnyOf: manyValues(51)}}}
		}, want("host-requirement steps[1].hostRequirements.attributes[0].anyOf")},
		{"an allOf of 51 values", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Attributes: []AttributeRequirement{{Name: "attr.worker.custom", AllOf: manyValues(51)}}}
		}, want("host-requirement steps[1].hostRequirements.attributes[0].allOf")},
		{"a present but empty anyOf beside an allOf", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Attributes: []AttributeRequirement{{Name: "attr.worker.custom", AnyOf: []string{}, AllOf: []string{"a"}}}}
		}, want("host-requirement steps[1].hostRequirements.attributes[0].anyOf")},
		{"a value of 100 characters", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Attributes: []AttributeRequirement{{Name: "attr.worker.custom", AnyOf: []string{"_" + strings.Repeat("a-", 49) + "z"}}}}
		}, nil},
		{"a value of 101 characters", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Attributes: []AttributeRequirement{{Name: "attr.worker.custom", AnyOf: []string{"a" + strings.Repeat("b", 100)}}}}
		}, want("host-requirement steps[1].hostRequirements.attributes[0].anyOf[0]")},
		{"a value with a space, one with a dot and one starting with a hyphen", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Attributes: []AttributeRequirement{{Name: "attr.worker.custom", AnyOf: []string{"a b", "a.b", "-a"}}}}
		}, want("host-requirement steps[1].hostRequirements.attributes[0].anyOf[0]",
			"host-requirement steps[1].hostRequirements.attributes[0].anyOf[1]",
			"host-requirement steps[1].hostRequirements.attributes[0].anyOf[2]")},
		{"a value that starts with an underscore and holds a hyphen", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Attributes: []AttributeRequirement{{Name: "attr.worker.custom", AnyOf: []string{"_a-b_1"}}}}
		}, nil},
		{"two allOf values for attr.worker.os.family", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Attributes: []AttributeRequirement{{Name: "attr.worker.os.family", AllOf: []string{"linux", "macos"}}}}
		}, want("host-requirement steps[1].hostRequirements.attributes[0].allOf")},
		{"two allOf values for attr.worker.cpu.arch", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Attributes: []AttributeRequirement{{Name: "attr.worker.cpu.arch", AllOf: []string{"x86_64", "arm64"}}}}
		}, want("host-requirement steps[1].hostRequirements.attributes[0].allOf")},
		{"one allOf value for attr.worker.os.family and two anyOf values", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Attributes: []AttributeRequirement{{Name: "attr.worker.os.family", AllOf: []string{"linux"}, AnyOf: []string{"linux", "macos"}}}}
		}, nil},
		{"two allOf values for a custom attribute", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Attributes: []AttributeRequirement{{Name: "attr.worker.custom", AllOf: []string{"a", "b"}}}}
		}, nil},
		{"two attributes of one name, compared without case", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Attributes: []AttributeRequirement{
				{Name: "attr.worker.custom", AnyOf: []string{"a"}}, {Name: "attr.Worker.CUSTOM", AnyOf: []string{"a"}}}}
		}, want("host-requirement steps[1].hostRequirements.attributes[1].name")},
		{"an amount with min equal to max", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: []AmountRequirement{{Name: "amount.worker.vcpu", Min: floatPointer(2), Max: floatPointer(2)}}}
		}, nil},
		{"an amount with only a max", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: []AmountRequirement{{Name: "amount.worker.vcpu", Max: floatPointer(2)}}}
		}, nil},
		{"an amount with a negative max", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: []AmountRequirement{{Name: "amount.worker.vcpu", Max: floatPointer(-2)}}}
		}, want("host-requirement steps[1].hostRequirements.amounts[0].max")},
		{"an attribute with both anyOf and allOf", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Attributes: []AttributeRequirement{{Name: "attr.worker.os.family", AnyOf: []string{"linux"}, AllOf: []string{"linux"}}}}
		}, nil},
		{"an attribute with an empty allOf entry", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Attributes: []AttributeRequirement{{Name: "attr.worker.custom", AllOf: []string{"linux", ""}}}}
		}, want("host-requirement steps[1].hostRequirements.attributes[0].allOf[1]")},
		{"an amount named like an attribute", func(j *Job) {
			j.Steps[1].HostRequirements = &HostRequirements{Amounts: []AmountRequirement{{Name: "attr.worker.os.family", Min: floatPointer(1)}}}
		}, want("host-requirement steps[1].hostRequirements.amounts[0].name")},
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

// The violations come in the same, sorted order on every run, though Variables is a map.
func TestValidateAdapterViolationsAreInAStableOrder(t *testing.T) {
	job := templateWith(t, func(j *Job) {
		j.JobEnvironments = []Environment{{Name: "E", Variables: map[string]string{"1a": "", "1b": "", "1c": "", "1d": "", "1e": "", "1f": ""}}}
	})
	first := Violations(Validate(job))
	if len(first) != 6 {
		t.Fatalf("%d violations, want 6: %+v", len(first), first)
	}
	for i := 1; i < len(first); i++ {
		if first[i-1].Path >= first[i].Path {
			t.Fatalf("the violations are not in sorted order: %+v", first)
		}
	}
	for i := 0; i < 20; i++ {
		if again := Violations(Validate(job)); !reflect.DeepEqual(again, first) {
			t.Fatalf("run %d gave another order:\n got %+v\nwant %+v", i, again, first)
		}
	}
}
