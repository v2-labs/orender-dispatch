package cli_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
)

// ribPath is an absolute path inside a scene that exists nowhere, so collect leaves it as written.
// It lies under the source of the rule that the test maps /Volumes/render with.
const ribPath = "/Volumes/render/shows/a/note.txt"

// aliasRig is a collected bundle with a symlinked alias of its directory in the same temporary
// directory (quickstart section 7).
func aliasRig(t *testing.T, mutate func(*bundle.CollectOptions)) (r *runRig, alias string) {
	t.Helper()
	r = newRunRig(t, "bundle", okScript(), mutate)
	alias = r.dir + "-alias"
	if err := os.Symlink(r.dir, alias); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	return r, alias
}

type testRule struct{ format, source, destination string }

// writeRules writes a pathmapping-1.0 document and returns its path.
func writeRules(t *testing.T, rules ...testRule) string {
	t.Helper()
	var items []string
	for _, r := range rules {
		items = append(items, fmt.Sprintf(`{"source_path_format":%q,"source_path":%q,"destination_path":%q}`, r.format, r.source, r.destination))
	}
	file := filepath.Join(t.TempDir(), "rules.json")
	doc := `{"version":"pathmapping-1.0","path_mapping_rules":[` + strings.Join(items, ",") + `]}`
	if err := os.WriteFile(file, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

// launcherArgs is the line of the arguments the launcher received, from the attempt's log.
func launcherArgs(t *testing.T, r *runRig, frame int) string {
	t.Helper()
	log := filepath.Join(r.dir, "run", "logs", "Render", fmt.Sprintf("frame=%d", frame), "attempt-1.stderr.log")
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, "log args: ") {
			return line
		}
	}
	t.Fatalf("no args line in %s:\n%s", log, data)
	return ""
}

// hasArg reports whether the args line holds the option followed by the value.
func hasArg(line, option, value string) bool {
	return strings.Contains(line, strconv.Quote(option)+" "+strconv.Quote(value))
}

func TestWithoutAMappingTheLauncherGetsTheAliasAsGiven(t *testing.T) {
	r, alias := aliasRig(t, nil)
	got := r.cmd(t, "run", r.start(t, alias)...)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	line := launcherArgs(t, r, 1)
	if !hasArg(line, "--bundle", alias) || !hasArg(line, "--output", alias+"/output") {
		t.Errorf("the launcher's arguments are not the alias's (the control of the next test):\n%s", line)
	}
}

func TestAMappingReachesTheLauncherAsTheMappedBundleAndOutput(t *testing.T) {
	r, alias := aliasRig(t, nil)
	rules := writeRules(t, testRule{"POSIX", alias, r.dir})
	got := r.cmd(t, "run", r.start(t, "--path-mapping", rules, alias)...)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	for _, frame := range []int{1, 2, 3} {
		line := launcherArgs(t, r, frame)
		if !hasArg(line, "--bundle", r.dir) || !hasArg(line, "--output", r.dir+"/output") || !hasArg(line, "--generated", r.dir+"/generated") {
			t.Errorf("frame %d: the launcher's arguments are not the mapped ones:\n%s", frame, line)
		}
		if strings.Contains(line, alias) {
			t.Errorf("frame %d: the alias reached the launcher:\n%s", frame, line)
		}
	}
	for _, frame := range []int{1, 2, 3} {
		out := filepath.Join(r.dir, fmt.Sprintf("output/shot.%04d.tif", frame))
		if info, err := os.Stat(out); err != nil || info.Size() == 0 {
			t.Errorf("the output of frame %d: %v", frame, err)
		}
	}
}

func TestAMappingChangesNoIdentityOfTheRun(t *testing.T) {
	// The same bundle run first as written and then through a mapping resumes the same state:
	// the identity is made of the parameters as given, never of mapped paths.
	r, alias := aliasRig(t, nil)
	if got := r.cmd(t, "run", r.start(t, alias)...); got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	rules := writeRules(t, testRule{"POSIX", alias, r.dir})
	got := r.cmd(t, "run", r.start(t, "--path-mapping", rules, alias)...)
	if got.code != 0 || !strings.Contains(got.stderr, "skipped") {
		t.Errorf("exit %d, want a resume that skips the finished tasks\n%s", got.code, got.stderr)
	}
}

func TestOnlyPathParametersAreMappedByTheRunCommand(t *testing.T) {
	r, alias := aliasRig(t, nil)
	// The install's directory is a STRING parameter (OpenRenderHome): a rule for it must not
	// apply, or the launcher would look for the install in a directory that does not exist.
	rules := writeRules(t, testRule{"POSIX", alias, r.dir}, testRule{"POSIX", r.home, "/nonexistent/home"})
	got := r.cmd(t, "run", r.start(t, "--path-mapping", rules, alias)...)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	line := launcherArgs(t, r, 1)
	if !hasArg(line, "--openrender-home", r.home) || strings.Contains(line, "/nonexistent") {
		t.Errorf("a STRING parameter was mapped:\n%s", line)
	}
	if !hasArg(line, "--bundle", r.dir) {
		t.Errorf("the PATH parameter was not mapped:\n%s", line)
	}
}

func TestAMappingNoRuleAppliesToLeavesTheArgumentsAsTheyAre(t *testing.T) {
	r, alias := aliasRig(t, nil)
	rules := writeRules(t, testRule{"POSIX", "/Volumes/render", "/mnt/render"})
	got := r.cmd(t, "run", r.start(t, "--path-mapping", rules, alias)...)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	if line := launcherArgs(t, r, 1); !hasArg(line, "--bundle", alias) {
		t.Errorf("the arguments changed although no rule applies:\n%s", line)
	}
}

// sceneHashes are the SHA-256 of every file of the bundle's scene directory, by path.
func sceneHashes(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(filepath.Join(dir, "scene"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		out[p] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestARibThatHoldsAnAbsolutePathReachesOrenderUnchanged(t *testing.T) {
	// The per-frame fixture with a line that names an absolute path no file answers to, one that a
	// rule below applies to: a rewrite of RIB contents at run time would change the bytes.
	r, alias := aliasRig(t, func(o *bundle.CollectOptions) {
		// A copy of the fixture directory, so that the archive and the texture are found next to
		// the scenes as they are for the original.
		data, err := filepath.Abs(filepath.Join("..", "bundle", "testdata", "scene-per-frame"))
		if err != nil {
			t.Fatal(err)
		}
		copied := t.TempDir()
		entries, err := os.ReadDir(data)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			text, err := os.ReadFile(filepath.Join(data, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(e.Name(), "shot.") {
				text = []byte(strings.Replace(string(text), "WorldBegin\n", "WorldBegin\n    Attribute \"user\" \"string note\" [\""+ribPath+"\"]\n", 1))
			}
			if err := os.WriteFile(filepath.Join(copied, e.Name()), text, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		o.Scenes = []string{filepath.Join(copied, "shot.0001.rib"), filepath.Join(copied, "shot.0002.rib"), filepath.Join(copied, "shot.0003.rib")}
		o.Shaders = []string{filepath.Join(copied, "wood.sl")}
		// The path lies under a shared root, so that verify accepts it and the run starts (a bundle
		// with an absolute path elsewhere does not verify).
		o.SharedRoots = []string{"/Volumes/render"}
	})
	before := sceneHashes(t, r.dir)
	holds := 0
	for p := range before {
		if data, _ := os.ReadFile(p); strings.Contains(string(data), ribPath) {
			holds++
		}
	}
	if holds != 3 {
		t.Fatalf("%d scene files hold %s after collect, want 3 (the precondition of the test)", holds, ribPath)
	}
	rules := writeRules(t, testRule{"POSIX", alias, r.dir}, testRule{"POSIX", "/Volumes/render", "/mnt/render"})
	got := r.cmd(t, "run", r.start(t, "--path-mapping", rules, alias)...)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	after := sceneHashes(t, r.dir)
	var names []string
	for p := range before {
		names = append(names, p)
	}
	sort.Strings(names)
	for _, p := range names {
		if after[p] != before[p] {
			t.Errorf("%s changed during the run", p)
		}
	}
	if len(after) != len(before) {
		t.Errorf("the scene directory holds %d files after the run, %d before", len(after), len(before))
	}
	if strings.Contains(got.stderr, "/mnt/render") {
		t.Errorf("a mapped path appears in the run's output:\n%s", got.stderr)
	}
}

func TestAMalformedRulesFileExitsTwoNamingTheRuleAndStartsNothing(t *testing.T) {
	tests := []struct {
		name string
		doc  string
		want []string
	}{
		{"a relative source in the second rule", `{"version":"pathmapping-1.0","path_mapping_rules":[{"source_path_format":"POSIX","source_path":"/a","destination_path":"/b"},{"source_path_format":"POSIX","source_path":"render/x","destination_path":"/b"}]}`, []string{"path_mapping_rules[1]", "source_path"}},
		{"an empty destination", `{"version":"pathmapping-1.0","path_mapping_rules":[{"source_path_format":"POSIX","source_path":"/a","destination_path":""}]}`, []string{"path_mapping_rules[0]", "destination_path"}},
		{"the URI format", `{"version":"pathmapping-1.0","path_mapping_rules":[{"source_path_format":"URI","source_path":"/a","destination_path":"/b"}]}`, []string{"path_mapping_rules[0]", "URI"}},
		{"another version", `{"version":"pathmapping-9.0","path_mapping_rules":[]}`, []string{"version", "pathmapping-9.0"}},
		{"not JSON", `source: x`, []string{"JSON"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r, alias := aliasRig(t, nil)
			file := filepath.Join(t.TempDir(), "rules.json")
			if err := os.WriteFile(file, []byte(tc.doc), 0o644); err != nil {
				t.Fatal(err)
			}
			got := r.cmd(t, "run", r.start(t, "--path-mapping", file, alias)...)
			if got.code != 2 {
				t.Fatalf("exit %d, want 2\n%s", got.code, got.stderr)
			}
			for _, w := range append(tc.want, "--path-mapping", file) {
				if !strings.Contains(got.stderr, w) {
					t.Errorf("stderr lacks %q:\n%s", w, got.stderr)
				}
			}
			if records := r.started(t); len(records) != 0 {
				t.Errorf("a process started before the refusal: %+v", records)
			}
			if _, err := os.Stat(filepath.Join(r.dir, "run")); err == nil {
				t.Error("a run directory was made before the refusal")
			}
		})
	}
}

func TestARulesFileThatCannotBeReadExitsTwo(t *testing.T) {
	r, alias := aliasRig(t, nil)
	missing := filepath.Join(t.TempDir(), "nope.json")
	got := r.cmd(t, "run", r.start(t, "--path-mapping", missing, alias)...)
	if got.code != 2 || !strings.Contains(got.stderr, missing) {
		t.Errorf("exit %d, want 2 naming the file\n%s", got.code, got.stderr)
	}
	if records := r.started(t); len(records) != 0 {
		t.Errorf("a process started: %+v", records)
	}
}

func TestAWindowsRuleWarnsOnceInTheEventsAndTheRunLogAndNeverMatches(t *testing.T) {
	r, alias := aliasRig(t, nil)
	// The WINDOWS rule's source is the alias itself, which would map the bundle if it applied.
	rules := writeRules(t, testRule{"WINDOWS", alias, "/nonexistent/win"}, testRule{"POSIX", alias, r.dir})
	got := r.cmd(t, "run", r.start(t, "--progress", "json", "--path-mapping", rules, alias)...)
	s := readStream(t, got.stdout)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	warnings := 0
	for _, e := range s.events {
		if e.str("kind") == "warning" && e.str("code") == "windows_path_rule_ignored" {
			warnings++
		}
	}
	if warnings != 1 {
		t.Errorf("%d windows_path_rule_ignored events, want 1", warnings)
	}
	if n := strings.Count(got.stderr, "warning windows_path_rule_ignored: "); n != 1 {
		t.Errorf("stderr holds the warning %d times:\n%s", n, got.stderr)
	}
	log, err := os.ReadFile(filepath.Join(r.dir, "run", "run.log"))
	if err != nil || strings.Count(string(log), "warning windows_path_rule_ignored: ") != 1 {
		t.Errorf("the run log holds the warning %d times (%v)", strings.Count(string(log), "windows_path_rule_ignored"), err)
	}
	if line := launcherArgs(t, r, 1); !hasArg(line, "--bundle", r.dir) {
		t.Errorf("the POSIX rule did not apply next to a WINDOWS one:\n%s", line)
	}
}

func TestNoWindowsWarningWithoutAWindowsRule(t *testing.T) {
	r, alias := aliasRig(t, nil)
	rules := writeRules(t, testRule{"POSIX", alias, r.dir})
	got := r.cmd(t, "run", r.start(t, "--path-mapping", rules, alias)...)
	if got.code != 0 || strings.Contains(got.stderr, "windows_path_rule_ignored") {
		t.Errorf("exit %d\n%s", got.code, got.stderr)
	}
}

func TestResumeTakesThePathMappingToo(t *testing.T) {
	// resume takes every option of run but --restart (contracts/cli.md).
	r, alias := aliasRig(t, nil)
	if got := r.cmd(t, "run", r.start(t, alias)...); got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	rules := writeRules(t, testRule{"POSIX", alias, r.dir})
	got := r.cmd(t, "resume", r.start(t, "--path-mapping", rules, alias)...)
	if got.code != 0 {
		t.Errorf("exit %d\n%s", got.code, got.stderr)
	}
}
