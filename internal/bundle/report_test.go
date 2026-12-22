package bundle

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/jobmodel"
)

func faultyReport() Report {
	return Report{
		Missing:       []string{"textures/wood.tex"},
		Changed:       []string{"scene/set.rib"},
		Unreferenced:  []string{"scene/extra.rib"},
		AbsolutePaths: []AbsolutePath{{File: "scene/shot.0001.rib", Line: 5, Statement: `Option "statistics"`, Path: "/var/log/x.txt"}},
		RuleViolations: []Violation{
			{Rule: RuleDisplayOutsideOutput, File: "scene/shot.0001.rib", Line: 3, Message: "the Display writes outside output/"},
			{Rule: RuleFramesMismatch, Message: "frames differ"},
		},
		TemplateErrors: []jobmodel.ValidationError{{Path: "$.name", Rule: jobmodel.RuleName, Message: "must not be empty"}},
		Procedurals:    []ProceduralFlag{{Kind: KindRunProgram, File: "scene/set.rib", Line: 9, Statement: "Procedural"}},
		Native:         []NativeFlag{{Path: "scene/x.so", Kind: KindELF}},
		Notes:          []Violation{{Rule: "flags-divergence", Message: "differs"}},
	}
}

func TestReportTextNamesEveryFindingOnALineOfItsOwn(t *testing.T) {
	lines := strings.Split(strings.TrimSuffix(faultyReport().Text(), "\n"), "\n")
	want := []string{
		"missing textures/wood.tex",
		"changed scene/set.rib",
		"unreferenced scene/extra.rib",
		"absolute-path scene/shot.0001.rib:5: /var/log/x.txt",
		"display-outside-output scene/shot.0001.rib:3: the Display writes outside output/",
		"frames-mismatch: frames differ",
		"template $.name: must not be empty",
		"procedural RunProgram scene/set.rib:9",
		"native elf scene/x.so",
		"note flags-divergence: differs",
	}
	for _, w := range want {
		found := false
		for _, l := range lines {
			if strings.Contains(l, w) {
				found = true
			}
		}
		if !found {
			t.Errorf("no line holds %q in:\n%s", w, strings.Join(lines, "\n"))
		}
	}
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			t.Errorf("an empty line in the report: %q", lines)
		}
	}
}

func TestReportTextOfAValidBundleSaysSo(t *testing.T) {
	text := Report{}.Text()
	if !strings.Contains(text, "ok") || strings.Contains(text, "missing") {
		t.Errorf("text = %q", text)
	}
}

func TestReportJSONIsOneObjectWithListsNeverNull(t *testing.T) {
	data, err := Report{}.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("not one JSON object: %v\n%s", err, data)
	}
	if string(raw["valid"]) != "true" {
		t.Errorf("valid = %s", raw["valid"])
	}
	for _, key := range []string{"missing", "changed", "unreferenced", "absolute_paths", "rule_violations", "template_errors", "procedurals", "native", "notes"} {
		if string(raw[key]) != "[]" {
			t.Errorf("%s = %s, want []", key, raw[key])
		}
	}
	data, err = faultyReport().JSON()
	if err != nil {
		t.Fatal(err)
	}
	var back struct {
		Valid          bool `json:"valid"`
		TemplateErrors []struct {
			Path, Rule, Message string
		} `json:"template_errors"`
		RuleViolations []Violation `json:"rule_violations"`
	}
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if back.Valid || len(back.TemplateErrors) != 1 || back.TemplateErrors[0].Path != "$.name" || len(back.RuleViolations) != 2 {
		t.Errorf("decoded = %+v\n%s", back, data)
	}
	if strings.Contains(string(data), "\n") {
		t.Errorf("the JSON is not on one line: %s", data)
	}
}
