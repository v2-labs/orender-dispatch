package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"runtime"
	"strings"
	"testing"
)

// result is what a run of Main wrote and returned.
type result struct {
	code        int
	stdout, err string
}

func runMain(t *testing.T, version string, args ...string) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Main(append([]string{"orender-dispatch"}, args...), Streams{In: strings.NewReader(""), Out: &stdout, Err: &stderr}, Deps{Version: version})
	return result{code: code, stdout: stdout.String(), err: stderr.String()}
}

func TestExitCodesAreTheNumbersOfTheContract(t *testing.T) {
	// Hand-copied from the table in contracts/cli.md ("Exit codes").
	tests := []struct {
		name string
		got  int
		want int
	}{
		{"success", ExitOK, 0},
		{"internal or I/O error", ExitInternal, 1},
		{"usage error", ExitUsage, 2},
		{"invalid bundle or template", ExitInvalid, 3},
		{"failed run", ExitFailedRun, 4},
		{"cancelled", ExitCancelled, 5},
		{"refused", ExitRefused, 6},
		{"environment", ExitEnvironment, 7},
	}
	for _, tc := range tests {
		if tc.got != tc.want {
			t.Errorf("%s: code %d, want %d", tc.name, tc.got, tc.want)
		}
	}
}

func TestUsageErrorsExitTwoAndWriteOnlyToStderr(t *testing.T) {
	tests := []struct {
		name string
		args []string
		say  string
	}{
		{"no subcommand", nil, "usage"},
		{"an unknown subcommand", []string{"frobnicate"}, "frobnicate"},
		{"an unknown option", []string{"version", "--bogus"}, "bogus"},
		{"a short option", []string{"version", "-j"}, "--"},
		{"an option before the subcommand", []string{"--json", "version"}, "json"},
		{"an operand the command does not take", []string{"version", "extra"}, "extra"},
		{"an option after an operand", []string{"version", "extra", "--json"}, "options must precede operands"},
		{"a bad value for a flag", []string{"version", "--json=maybe"}, "json"},
	}
	if len(tests) == 0 {
		t.Fatal("empty table")
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := runMain(t, "dev", tc.args...)
			if got.code != 2 {
				t.Fatalf("exit code %d, want 2 (stderr %q)", got.code, got.err)
			}
			if got.stdout != "" {
				t.Fatalf("a usage error wrote to stdout: %q", got.stdout)
			}
			if !strings.Contains(strings.ToLower(got.err), strings.ToLower(tc.say)) {
				t.Fatalf("stderr %q does not mention %q", got.err, tc.say)
			}
		})
	}
}

func TestHelpPrintsUsageOnStdoutAndExitsZero(t *testing.T) {
	tests := []struct {
		name string
		args []string
		say  []string
	}{
		{"the tool", []string{"--help"}, []string{"Usage: orender-dispatch", "version", "print the tool's version"}},
		{"a subcommand", []string{"version", "--help"}, []string{"Usage: orender-dispatch version [--json]", "--json"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := runMain(t, "dev", tc.args...)
			if got.code != 0 || got.err != "" {
				t.Fatalf("exit code %d, stderr %q, want 0 and nothing", got.code, got.err)
			}
			for _, text := range tc.say {
				if !strings.Contains(got.stdout, text) {
					t.Errorf("usage lacks %q:\n%s", text, got.stdout)
				}
			}
		})
	}
}

func TestVersionText(t *testing.T) {
	got := runMain(t, "", "version")
	if got.code != 0 || got.err != "" {
		t.Fatalf("exit code %d, stderr %q", got.code, got.err)
	}
	for _, text := range []string{
		"orender-dispatch dev\n",
		runtime.Version(),
		runtime.GOOS + "/" + runtime.GOARCH,
		"progress schema 1.0.0",
	} {
		if !strings.Contains(got.stdout, text) {
			t.Errorf("version output lacks %q:\n%s", text, got.stdout)
		}
	}
	if given := runMain(t, "1.2.3-test", "version"); !strings.HasPrefix(given.stdout, "orender-dispatch 1.2.3-test\n") {
		t.Errorf("a given version is not printed first:\n%s", given.stdout)
	}
}

func TestVersionJSONIsOneObject(t *testing.T) {
	got := runMain(t, "1.2.3-test", "version", "--json")
	if got.code != 0 || got.err != "" {
		t.Fatalf("exit code %d, stderr %q", got.code, got.err)
	}
	if strings.Count(strings.TrimSpace(got.stdout), "\n") != 0 || !strings.HasSuffix(got.stdout, "\n") {
		t.Fatalf("not one line:\n%q", got.stdout)
	}
	var object map[string]string
	if err := json.Unmarshal([]byte(got.stdout), &object); err != nil {
		t.Fatalf("not a JSON object of strings: %v\n%s", err, got.stdout)
	}
	want := map[string]string{
		"version":                 "1.2.3-test",
		"go_version":              runtime.Version(),
		"target":                  runtime.GOOS + "/" + runtime.GOARCH,
		"progress_schema_version": "1.0.0",
	}
	if len(object) != len(want) {
		t.Fatalf("object = %v, want %v", object, want)
	}
	for key, value := range want {
		if object[key] != value {
			t.Errorf("%s = %q, want %q", key, object[key], value)
		}
	}
}

func TestVersionJSONWritesHTMLCharactersAsTheyAre(t *testing.T) {
	// contracts/cli.md: every --json output of the tool writes < > & as they are.
	const version = "1.0.0+a&b<c>"
	got := runMain(t, version, "version", "--json")
	if got.code != 0 || got.err != "" {
		t.Fatalf("exit code %d, stderr %q", got.code, got.err)
	}
	if strings.Count(strings.TrimSpace(got.stdout), "\n") != 0 || !strings.HasSuffix(got.stdout, "\n") {
		t.Fatalf("not one line:\n%q", got.stdout)
	}
	if !strings.Contains(got.stdout, `"version":"1.0.0+a&b<c>"`) {
		t.Errorf("the characters < > & are not written as they are:\n%s", got.stdout)
	}
	var object map[string]string
	if err := json.Unmarshal([]byte(got.stdout), &object); err != nil || object["version"] != version {
		t.Errorf("the version reads back as %q (%v), want %q", object["version"], err, version)
	}
}

// probe is a command table of fakes that records what reached them.
type probe struct {
	json     bool
	name     string
	operands []string
	ran      string
}

func (p *probe) table() []command {
	return []command{
		{
			name: "echo", summary: "a fake command", usage: "[--json] [--name <n>] <word>...",
			define: func(fs *flag.FlagSet) {
				fs.BoolVar(&p.json, "json", false, "print JSON")
				fs.StringVar(&p.name, "name", "", "a name")
			},
			minOperands: 1, maxOperands: -1,
			run: func(inv invocation) int { p.ran = "echo"; p.operands = inv.operands; return ExitInvalid },
		},
		{
			name: "group", summary: "a fake group",
			sub: []command{{
				name: "leaf", summary: "a fake leaf", usage: "<one>", minOperands: 1, maxOperands: 1,
				run: func(inv invocation) int { p.ran = "group leaf"; p.operands = inv.operands; return ExitRefused },
			}},
		},
	}
}

func runProbe(t *testing.T, p *probe, args ...string) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := newApp(Streams{In: strings.NewReader(""), Out: &stdout, Err: &stderr}, p.table()).run(args)
	return result{code: code, stdout: stdout.String(), err: stderr.String()}
}

func TestACommandAddedToTheTableIsRunWithoutEditingASwitch(t *testing.T) {
	p := &probe{}
	got := runProbe(t, p, "echo", "a", "b")
	if got.code != ExitInvalid || p.ran != "echo" || strings.Join(p.operands, ",") != "a,b" {
		t.Fatalf("code %d, ran %q, operands %v, stderr %q", got.code, p.ran, p.operands, got.err)
	}
}

func TestOptionsTakeBothForms(t *testing.T) {
	for _, args := range [][]string{
		{"echo", "--name", "x", "--json", "word"},
		{"echo", "--name=x", "--json=true", "word"},
	} {
		p := &probe{}
		got := runProbe(t, p, args...)
		if got.code != ExitInvalid || p.name != "x" || !p.json || strings.Join(p.operands, ",") != "word" {
			t.Errorf("args %v: code %d, name %q, json %v, operands %v, stderr %q", args, got.code, p.name, p.json, p.operands, got.err)
		}
	}
}

func TestDoubleDashEndsTheOptions(t *testing.T) {
	p := &probe{}
	got := runProbe(t, p, "echo", "--json", "--", "--name", "-x")
	if got.code != ExitInvalid || !p.json || p.name != "" || strings.Join(p.operands, ",") != "--name,-x" {
		t.Fatalf("code %d, json %v, name %q, operands %v, stderr %q", got.code, p.json, p.name, p.operands, got.err)
	}
}

func TestOperandCountsAreChecked(t *testing.T) {
	p := &probe{}
	if got := runProbe(t, p, "echo"); got.code != ExitUsage || p.ran != "" {
		t.Errorf("echo with no operand: code %d, ran %q, stderr %q", got.code, p.ran, got.err)
	}
	if got := runProbe(t, p, "group", "leaf"); got.code != ExitUsage || p.ran != "" {
		t.Errorf("leaf with no operand: code %d, ran %q", got.code, p.ran)
	}
	if got := runProbe(t, p, "group", "leaf", "a", "b"); got.code != ExitUsage || p.ran != "" {
		t.Errorf("leaf with two operands: code %d, ran %q", got.code, p.ran)
	}
}

func TestGroupsSelectASubcommand(t *testing.T) {
	p := &probe{}
	if got := runProbe(t, p, "group", "leaf", "x"); got.code != ExitRefused || p.ran != "group leaf" {
		t.Fatalf("code %d, ran %q, stderr %q", got.code, p.ran, got.err)
	}
	if got := runProbe(t, p, "group"); got.code != ExitUsage || !strings.Contains(got.err, "leaf") {
		t.Errorf("a group alone: code %d, stderr %q, want a usage error that lists leaf", got.code, got.err)
	}
	if got := runProbe(t, p, "group", "nope"); got.code != ExitUsage || !strings.Contains(got.err, "nope") {
		t.Errorf("an unknown leaf: code %d, stderr %q", got.code, got.err)
	}
	help := runProbe(t, p, "group", "--help")
	if help.code != 0 || !strings.Contains(help.stdout, "leaf") || !strings.Contains(help.stdout, "a fake leaf") {
		t.Errorf("group --help: code %d, stdout %q", help.code, help.stdout)
	}
	leafHelp := runProbe(t, p, "group", "leaf", "--help")
	if leafHelp.code != 0 || !strings.Contains(leafHelp.stdout, "Usage: orender-dispatch group leaf <one>") {
		t.Errorf("group leaf --help: code %d, stdout %q", leafHelp.code, leafHelp.stdout)
	}
}

func TestHelpListsEveryCommandOfTheTable(t *testing.T) {
	p := &probe{}
	got := runProbe(t, p, "--help")
	for _, name := range []string{"echo", "a fake command", "group", "a fake group"} {
		if !strings.Contains(got.stdout, name) {
			t.Errorf("usage lacks %q:\n%s", name, got.stdout)
		}
	}
	echoHelp := runProbe(t, p, "echo", "--help")
	for _, text := range []string{"--json", "print JSON", "--name"} {
		if !strings.Contains(echoHelp.stdout, text) {
			t.Errorf("echo --help lacks %q:\n%s", text, echoHelp.stdout)
		}
	}
}

func TestTheRealTableHasNoDuplicateNames(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range commands(Deps{}) {
		if c.name == "" || seen[c.name] {
			t.Fatalf("command name %q is empty or duplicated", c.name)
		}
		seen[c.name] = true
	}
	if !seen["version"] {
		t.Fatal("the table has no version command")
	}
}
