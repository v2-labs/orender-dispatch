package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// jobmodelTestdata is the absolute path of a fixture of internal/jobmodel.
func jobmodelTestdata(t *testing.T, name string) string {
	t.Helper()
	abs, err := filepath.Abs(filepath.Join("..", "jobmodel", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(abs); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	return abs
}

// writeTempFile writes a file in a fresh directory and returns its path.
func writeTempFile(t *testing.T, name, content string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

func nonEmptyLines(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestTemplateValidateAcceptsAValidTemplate(t *testing.T) {
	for _, file := range []string{"valid/render-prestep.json", "valid/render-only.json", "valid/adapter-additions.json"} {
		t.Run(file, func(t *testing.T) {
			r := runMain(t, "t", "template", "validate", jobmodelTestdata(t, file))
			if r.code != ExitOK {
				t.Fatalf("code %d, want 0\nstdout: %s\nstderr: %s", r.code, r.stdout, r.err)
			}
			if got := nonEmptyLines(r.stdout); len(got) != 1 || got[0] != "ok" {
				t.Fatalf("stdout %q, want the one line \"ok\"", r.stdout)
			}
			if r.err != "" {
				t.Fatalf("stderr %q, want nothing", r.err)
			}
		})
	}
}

// The quickstart's second command (section 3): the cycle template exits 3 and names the cycle.
func TestTemplateValidateTheCycleTemplate(t *testing.T) {
	r := runMain(t, "t", "template", "validate", jobmodelTestdata(t, "invalid/cycle.json"))
	if r.code != ExitInvalid {
		t.Fatalf("code %d, want 3\nstdout: %s\nstderr: %s", r.code, r.stdout, r.err)
	}
	lines := nonEmptyLines(r.stdout)
	if len(lines) != 1 {
		t.Fatalf("stdout holds %d lines, want one error:\n%s", len(lines), r.stdout)
	}
	// The path is the first step of the cycle, as internal/jobmodel reports it.
	for _, want := range []string{"steps[0]", "dependency-cycle", "A -> B -> A"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("the error line %q does not hold %q", lines[0], want)
		}
	}
	if r.err != "" {
		t.Errorf("stderr %q: the errors belong on stdout", r.err)
	}
}

// Every error line carries the JSON path and the rule id of its violation.
func TestTemplateValidateEveryErrorLineCarriesItsPathAndRule(t *testing.T) {
	r := runMain(t, "t", "template", "validate", jobmodelTestdata(t, "invalid/type-mismatch.json"))
	if r.code != ExitInvalid {
		t.Fatalf("code %d, want 3\nstdout: %s\nstderr: %s", r.code, r.stdout, r.err)
	}
	// Hand-written from the fixture (internal/jobmodel's validate_structure_test.go).
	paths := []string{
		"parameterDefinitions[1].default",
		"parameterDefinitions[2].default",
		"parameterDefinitions[3].allowedValues[1]",
		"parameterDefinitions[4].minValue",
		"parameterDefinitions[5].minLength",
		"parameterDefinitions[6].objectType",
		"parameterDefinitions[7].dataFlow",
		"parameterDefinitions[8].maxValue",
		"parameterDefinitions[9].default",
	}
	lines := nonEmptyLines(r.stdout)
	if len(lines) != len(paths) {
		t.Fatalf("%d lines, want %d:\n%s", len(lines), len(paths), r.stdout)
	}
	for i, path := range paths {
		if !strings.HasPrefix(lines[i], path+": ") || !strings.Contains(lines[i], "(rule type-mismatch)") {
			t.Errorf("line %d is %q, want it to start with %q and end with (rule type-mismatch)", i, lines[i], path+": ")
		}
	}
}

func TestTemplateValidateJSON(t *testing.T) {
	type output struct {
		Valid  bool `json:"valid"`
		Errors []struct {
			Path    string `json:"path"`
			Rule    string `json:"rule"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	decode := func(t *testing.T, text string) output {
		t.Helper()
		if strings.Count(strings.TrimSpace(text), "\n") != 0 {
			t.Fatalf("stdout is not one JSON object on one line:\n%s", text)
		}
		var out output
		decoder := json.NewDecoder(strings.NewReader(text))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&out); err != nil {
			t.Fatalf("stdout is not the JSON object of the contract: %v\n%s", err, text)
		}
		return out
	}
	t.Run("a valid template", func(t *testing.T) {
		r := runMain(t, "t", "template", "validate", "--json", jobmodelTestdata(t, "valid/render-prestep.json"))
		if r.code != ExitOK {
			t.Fatalf("code %d\n%s%s", r.code, r.stdout, r.err)
		}
		out := decode(t, r.stdout)
		if !out.Valid || len(out.Errors) != 0 {
			t.Fatalf("output %+v, want valid with no errors", out)
		}
		if !strings.Contains(r.stdout, `"errors":[]`) {
			t.Fatalf("an empty list must be written as [], not null: %s", r.stdout)
		}
	})
	t.Run("a template with errors", func(t *testing.T) {
		r := runMain(t, "t", "template", "validate", "--json", jobmodelTestdata(t, "invalid/type-mismatch.json"))
		if r.code != ExitInvalid {
			t.Fatalf("code %d, want 3\n%s%s", r.code, r.stdout, r.err)
		}
		out := decode(t, r.stdout)
		if out.Valid || len(out.Errors) != 9 {
			t.Fatalf("output has valid=%v and %d errors, want false and 9", out.Valid, len(out.Errors))
		}
		first := out.Errors[0]
		if first.Path != "parameterDefinitions[1].default" || first.Rule != "type-mismatch" || first.Message == "" {
			t.Fatalf("first error %+v", first)
		}
		if r.err != "" {
			t.Fatalf("stderr %q, want nothing", r.err)
		}
	})
	t.Run("the cycle template", func(t *testing.T) {
		r := runMain(t, "t", "template", "validate", "--json", jobmodelTestdata(t, "invalid/cycle.json"))
		out := decode(t, r.stdout)
		if r.code != ExitInvalid || len(out.Errors) != 1 || out.Errors[0].Rule != "dependency-cycle" || out.Errors[0].Path != "steps[0]" {
			t.Fatalf("code %d, output %+v", r.code, out)
		}
	})
}

// The JSON is readable: a message with < or > is not written as \u003c.
func TestTemplateValidateJSONDoesNotEscapeAngleBrackets(t *testing.T) {
	r := runMain(t, "t", "template", "validate", "--json", jobmodelTestdata(t, "invalid/host-requirement.json"))
	if r.code != ExitInvalid || !strings.Contains(r.stdout, "amount.<name>") || strings.Contains(r.stdout, `\u003c`) {
		t.Fatalf("code %d, stdout %s", r.code, r.stdout)
	}
}

// A template that cannot be decoded is exit 3 with an error that names the path and the rule
// "decode", as bundle verify reports it.
func TestTemplateValidateDecodeErrors(t *testing.T) {
	tests := []struct {
		name    string
		content string
		path    string
		message string
	}{
		{"an unknown field", `{"specificationVersion": "jobtemplate-2023-09", "name": "x", "bogus": 1, "steps": []}`, "bogus", "unknown field"},
		{"an unknown field in a step", `{"specificationVersion": "jobtemplate-2023-09", "name": "x", "steps": [{"name": "s", "script": {"actions": {"onRun": {"command": "c", "shell": "sh"}}}}]}`, "steps[0].script.actions.onRun.shell", "unknown field"},
		{"another specification version", `{"specificationVersion": "jobtemplate-2024-01", "name": "x", "steps": []}`, "specificationVersion", "jobtemplate-2023-09"},
		{"not JSON", `this is not json`, "", ""},
		{"a JSON array", `[1, 2]`, "", ""},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			file := writeTempFile(t, "template.json", tc.content)
			r := runMain(t, "t", "template", "validate", file)
			if r.code != ExitInvalid {
				t.Fatalf("code %d, want 3\nstdout: %s\nstderr: %s", r.code, r.stdout, r.err)
			}
			lines := nonEmptyLines(r.stdout)
			if len(lines) != 1 || !strings.Contains(lines[0], "(rule decode)") {
				t.Fatalf("stdout %q, want one line ending in (rule decode)", r.stdout)
			}
			if tc.path != "" && !strings.HasPrefix(lines[0], tc.path+": ") {
				t.Errorf("line %q does not start with the path %q", lines[0], tc.path)
			}
			if !strings.Contains(lines[0], tc.message) {
				t.Errorf("line %q does not hold %q", lines[0], tc.message)
			}
			js := runMain(t, "t", "template", "validate", "--json", file)
			if js.code != ExitInvalid || !strings.Contains(js.stdout, `"rule":"decode"`) || !strings.Contains(js.stdout, `"valid":false`) {
				t.Errorf("--json: code %d, stdout %q", js.code, js.stdout)
			}
		})
	}
}

func TestTemplateValidateAnUnreadableFile(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent.json")
	tests := []struct {
		name string
		path string
	}{
		{"a file that does not exist", missing},
		{"a directory", t.TempDir()},
	}
	for _, tc := range tests {
		for _, form := range []struct {
			name string
			args []string
		}{{"text", []string{"template", "validate", tc.path}}, {"json", []string{"template", "validate", "--json", tc.path}}} {
			args := form.args
			t.Run(tc.name+", "+form.name, func(t *testing.T) {
				r := runMain(t, "t", args...)
				if r.code != ExitInvalid {
					t.Fatalf("code %d, want 3\nstdout: %s\nstderr: %s", r.code, r.stdout, r.err)
				}
				if r.stdout != "" {
					t.Errorf("stdout %q: a file that cannot be read is a diagnostic for stderr", r.stdout)
				}
				if !strings.Contains(r.err, tc.path) {
					t.Errorf("stderr %q does not name the file", r.err)
				}
			})
		}
	}
}

func TestTemplateValidateUsageErrors(t *testing.T) {
	valid := jobmodelTestdata(t, "valid/render-prestep.json")
	tests := []struct {
		name string
		args []string
		say  string
	}{
		{"no operand", []string{"template", "validate"}, "operand"},
		{"two operands", []string{"template", "validate", valid, valid}, "unexpected operand"},
		{"an option after the operand", []string{"template", "validate", valid, "--json"}, "options must precede operands"},
		{"an unknown option", []string{"template", "validate", "--strict", valid}, "strict"},
		{"no subcommand", []string{"template"}, "validate"},
		{"an unknown subcommand", []string{"template", "check"}, "check"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := runMain(t, "t", tc.args...)
			if r.code != ExitUsage || r.stdout != "" || !strings.Contains(r.err, tc.say) {
				t.Fatalf("code %d, stdout %q, stderr %q; want 2, nothing and a mention of %q", r.code, r.stdout, r.err, tc.say)
			}
		})
	}
}

func TestTemplateHelp(t *testing.T) {
	r := runMain(t, "t", "template", "--help")
	if r.code != ExitOK || !strings.Contains(r.stdout, "validate") {
		t.Fatalf("template --help: code %d\n%s", r.code, r.stdout)
	}
	r = runMain(t, "t", "template", "validate", "--help")
	if r.code != ExitOK || !strings.Contains(r.stdout, "--json") || !strings.Contains(r.stdout, "<template.json>") {
		t.Fatalf("template validate --help: code %d\n%s", r.code, r.stdout)
	}
	top := runMain(t, "t", "--help")
	if !strings.Contains(top.stdout, "template") {
		t.Fatalf("the top-level help does not list template:\n%s", top.stdout)
	}
}

// The command reads only the file it is given: it writes nothing and works with no Deps.
func TestTemplateValidateNeedsNoDeps(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Main([]string{"orender-dispatch", "template", "validate", jobmodelTestdata(t, "valid/render-only.json")},
		Streams{In: strings.NewReader(""), Out: &stdout, Err: &stderr}, Deps{})
	if code != ExitOK || strings.TrimSpace(stdout.String()) != "ok" {
		t.Fatalf("code %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}
