package cli_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/cli"
	"github.com/v2-labs/orender-dispatch/internal/runstate"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// cmd runs the subcommand name with args, as the program would.
func (r *runRig) cmd(t *testing.T, name string, args ...string) outcome {
	t.Helper()
	var stdout, stderr bytes.Buffer
	streams := cli.Streams{In: strings.NewReader(""), Out: &stdout, Err: &stderr}
	code := cli.Main(append([]string{"orender-dispatch", name}, args...), streams, r.deps())
	return outcome{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

// start is the arguments every run of this rig takes before its own: the capacity, the install.
func (r *runRig) start(t *testing.T, own ...string) []string {
	t.Helper()
	return append(append(capacity(t, 2, 2), "--openrender-home", r.home), own...)
}

// renders are the records of the orender processes started so far, by frame.
func (r *runRig) renders(t *testing.T) []int {
	t.Helper()
	var frames []int
	for _, rec := range withoutProbes(teststub.ReadRecords(t, r.record)) {
		if rec.Argv[0] == "orender" {
			frames = append(frames, rec.Frame)
		}
	}
	return frames
}

func (r *runRig) stateFile() string { return filepath.Join(r.dir, bundle.RunDir, runstate.FileName) }

func (r *runRig) loadState(t *testing.T, runDir string) runstate.State {
	t.Helper()
	s, err := runstate.NewFileStore(runstate.OSFS(), runDir).Load()
	if err != nil {
		t.Fatalf("loading the state of %s: %v", runDir, err)
	}
	return s
}

func fileSHA(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestRunKeepsItsStateAndAnotherRunSkipsWhatIsDone(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	first := r.cmd(t, "run", r.start(t, r.dir)...)
	if first.code != 0 {
		t.Fatalf("exit %d\n%s", first.code, first.stderr)
	}
	state := r.loadState(t, filepath.Join(r.dir, bundle.RunDir))
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(state.RunID) || len(state.Tasks) != 5 {
		t.Fatalf("state: run id %q, %d tasks", state.RunID, len(state.Tasks))
	}
	if state.Identity.ManifestSHA256 != fileSHA(t, filepath.Join(r.dir, bundle.ManifestFile)) || state.Identity.TemplateSHA256 != fileSHA(t, filepath.Join(r.dir, bundle.TemplateFile)) {
		t.Errorf("the identity does not hold the hashes of manifest.json and template.json: %+v", state.Identity)
	}
	for id, task := range state.Tasks {
		if task.State != runstate.TaskSucceeded || len(task.Attempts) != 1 || len(task.Outputs) == 0 {
			t.Errorf("task %s = %+v", id, task)
		}
	}
	rendered := len(r.renders(t))

	second := r.cmd(t, "run", r.start(t, r.dir)...)
	if second.code != 0 {
		t.Fatalf("second run: exit %d\n%s", second.code, second.stderr)
	}
	if got := strings.Count(second.stderr, "skipped: outputs-match"); got != 5 {
		t.Errorf("%d skipped lines, want 5:\n%s", got, second.stderr)
	}
	for _, want := range []string{"run resumed", "run succeeded: 0 succeeded, 0 failed, 0 cancelled, 5 skipped"} {
		if !strings.Contains(second.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, second.stderr)
		}
	}
	if got := len(r.renders(t)); got != rendered {
		t.Errorf("the second run started %d more renders, want none", got-rendered)
	}
	if again := r.loadState(t, filepath.Join(r.dir, bundle.RunDir)); again.RunID != state.RunID {
		t.Errorf("the run id changed on resume: %s then %s", state.RunID, again.RunID)
	}

	// A different thread count is not another run: it changes no image (FR-039).
	third := r.cmd(t, "run", "--processes", "1", "--threads", "1", "--openrender-home", r.home, r.dir)
	if third.code != 0 || strings.Count(third.stderr, "skipped: outputs-match") != 5 {
		t.Errorf("a run with other threads: exit %d\n%s", third.code, third.stderr)
	}
}

func TestResumeRendersOnlyTheFrameThatFailed(t *testing.T) {
	two := 2
	failing := okScript()
	failing.Cases = []teststub.Case{{Frame: &two, Script: teststub.Script{Exit: 255}}}
	r := newRunRig(t, "bundle", failing, nil)
	got := r.cmd(t, "run", r.start(t, "--retries", "0", r.dir)...)
	if got.code != 4 {
		t.Fatalf("exit %d, want 4\n%s", got.code, got.stderr)
	}
	if state := r.loadState(t, filepath.Join(r.dir, bundle.RunDir)); state.Tasks["Render/frame=2"].State != runstate.TaskFailed || state.Tasks["Render/frame=1"].State != runstate.TaskSucceeded {
		t.Errorf("state after the failure: %+v", state.Tasks)
	}
	r.setScript(t, okScript())
	before := len(r.renders(t))
	resumed := r.cmd(t, "resume", r.start(t, r.dir)...)
	if resumed.code != 0 {
		t.Fatalf("resume: exit %d\n%s", resumed.code, resumed.stderr)
	}
	if got := r.renders(t)[before:]; !slices.Equal(got, []int{2}) {
		t.Errorf("resume rendered frames %v, want only frame 2", got)
	}
	if !strings.Contains(resumed.stderr, "run succeeded: 1 succeeded, 0 failed, 0 cancelled, 4 skipped") {
		t.Errorf("stderr:\n%s", resumed.stderr)
	}
}

func TestResumeIsRunWithoutRestartAndNeedsAState(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	got := r.cmd(t, "resume", r.start(t, r.dir)...)
	if got.code != 6 || !strings.Contains(got.stderr, "no saved state") {
		t.Errorf("resume with no state: exit %d, want 6\n%s", got.code, got.stderr)
	}
	if n := len(withoutProbes(teststub.ReadRecords(t, r.record))); n != 0 {
		t.Errorf("%d tools started for a refused resume", n)
	}
	if _, err := os.Stat(r.stateFile()); err == nil {
		t.Error("a refused resume left a state file")
	}
	if got := r.cmd(t, "resume", r.start(t, "--restart", r.dir)...); got.code != 2 {
		t.Errorf("resume --restart: exit %d, want 2 (resume has no --restart)\n%s", got.code, got.stderr)
	}
	if got := r.cmd(t, "run", r.start(t, r.dir)...); got.code != 0 {
		t.Fatalf("run: exit %d\n%s", got.code, got.stderr)
	}
	if got := r.cmd(t, "resume", r.start(t, r.dir)...); got.code != 0 || !strings.Contains(got.stderr, "5 skipped") {
		t.Errorf("resume after a run: exit %d\n%s", got.code, got.stderr)
	}
}

func TestRetriesDefaultToTwoAndFailAfterThreeAttempts(t *testing.T) {
	two := 2
	script := okScript()
	script.Cases = []teststub.Case{{Frame: &two, Script: teststub.Script{Exit: 255, Stderr: "cannot write output\n"}}}
	r := newRunRig(t, "bundle", script, nil)
	got := r.cmd(t, "run", r.start(t, r.dir)...)
	if got.code != 4 {
		t.Fatalf("exit %d, want 4\n%s", got.code, got.stderr)
	}
	count := 0
	for _, f := range r.renders(t) {
		if f == 2 {
			count++
		}
	}
	if count != 3 {
		t.Errorf("frame 2 was rendered %d times, want 3 (the first attempt and two retries)", count)
	}
	for _, want := range []string{"in 2s", "in 4s", "attempt 3 of 3"} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, got.stderr)
		}
	}
	// The underlying reason stays in the first attempt's own log (spec edge case).
	log, err := os.ReadFile(filepath.Join(r.dir, "run", "logs", "Render", "frame=2", "attempt-1.stderr.log"))
	if err != nil || !strings.Contains(string(log), "cannot write output\n") {
		t.Errorf("attempt-1.stderr.log = %q, %v", log, err)
	}
	state := r.loadState(t, filepath.Join(r.dir, "run"))
	if task := state.Tasks["Render/frame=2"]; task.State != runstate.TaskFailed || len(task.Attempts) != 3 {
		t.Errorf("state of frame 2 = %+v", task)
	}
}

func TestARetrySucceedsAndRetriesZeroGivesUpAtOnce(t *testing.T) {
	two := 2
	script := okScript()
	script.CounterDir = t.TempDir()
	script.Cases = []teststub.Case{{Frame: &two, Attempt: 1, Script: teststub.Script{Exit: 255}}}
	r := newRunRig(t, "bundle", script, nil)
	got := r.cmd(t, "run", r.start(t, "--retries", "1", r.dir)...)
	if got.code != 0 || !strings.Contains(got.stderr, "will retry (frame 2, attempt 1") {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	if state := r.loadState(t, filepath.Join(r.dir, "run")); len(state.Tasks["Render/frame=2"].Attempts) != 2 {
		t.Errorf("attempts of frame 2: %+v", state.Tasks["Render/frame=2"].Attempts)
	}

	r2 := newRunRig(t, "bundle", script, nil)
	script.CounterDir = t.TempDir()
	r2.setScript(t, script)
	if got := r2.cmd(t, "run", r2.start(t, "--retries", "0", r2.dir)...); got.code != 4 || strings.Contains(got.stderr, "will retry") {
		t.Errorf("--retries 0: exit %d\n%s", got.code, got.stderr)
	}
	if got := r2.cmd(t, "run", r2.start(t, "--retries", "-1", r2.dir)...); got.code != 2 {
		t.Errorf("--retries -1: exit %d, want 2\n%s", got.code, got.stderr)
	}
}

func TestAStateOfAnotherRunIsRefusedBeforeAnythingStarts(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	// The stub writes the manifest's outputs, which are in output/, so a run that is to write to
	// output2/ fails on its missing files (exit 4). It leaves a state of its own all the same.
	if got := r.cmd(t, "run", r.start(t, "--retries", "0", "--param", "OutputDir=output2", r.dir)...); got.code != 4 {
		t.Fatalf("exit %d, want 4\n%s", got.code, got.stderr)
	}
	rendered := len(r.renders(t))
	stateBefore, _ := os.ReadFile(r.stateFile())

	// Other parameters: a run with another output directory is not this run. (The frames are
	// not part of the identity: see TestAWiderOrNarrowerRangeResumesTheSameRun.)
	got := r.cmd(t, "run", r.start(t, r.dir)...)
	if got.code != 6 || !strings.Contains(got.stderr, "the parameters") || !strings.Contains(got.stderr, "--restart") {
		t.Errorf("other parameters: exit %d\n%s", got.code, got.stderr)
	}
	// A state of another bundle, copied in.
	other := newRunRig(t, "other", okScript(), func(o *bundle.CollectOptions) { o.Name = "another" })
	if err := os.MkdirAll(filepath.Join(other.dir, "run"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other.stateFile(), stateBefore, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"run", "resume"} {
		got = other.cmd(t, name, other.start(t, other.dir)...)
		if got.code != 6 || !strings.Contains(got.stderr, "manifest.json") {
			t.Errorf("%s over another bundle's state: exit %d\n%s", name, got.code, got.stderr)
		}
	}
	if n := len(other.renders(t)); n != 0 {
		t.Errorf("%d frames rendered over a refused state", n)
	}
	if got := len(r.renders(t)); got != rendered {
		t.Errorf("a refused run started %d renders", got-rendered)
	}
	if after, _ := os.ReadFile(r.stateFile()); !bytes.Equal(after, stateBefore) {
		t.Error("a refused run changed the state file")
	}
	if data, _ := os.ReadFile(other.stateFile()); !bytes.Equal(data, stateBefore) {
		t.Error("a refused run changed the foreign state file")
	}

	// --restart discards the state of another run and starts again.
	got = r.cmd(t, "run", r.start(t, "--restart", r.dir)...)
	if got.code != 0 || strings.Contains(got.stderr, "skipped: outputs-match") || !strings.Contains(got.stderr, "5 succeeded") {
		t.Errorf("--restart: exit %d\n%s", got.code, got.stderr)
	}
	if got := len(r.renders(t)); got != rendered+3 {
		t.Errorf("--restart rendered %d frames, want 3", got-rendered)
	}
}

func TestRestartRendersEverythingAgainAndStartsTheRunLogOver(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	r.cmd(t, "run", r.start(t, r.dir)...)
	rendered := len(r.renders(t))
	logPath := filepath.Join(r.dir, "run", "run.log")

	r.cmd(t, "run", r.start(t, r.dir)...) // a resume: the log goes on
	data, err := os.ReadFile(logPath)
	if err != nil || strings.Count(string(data), "run started") != 1 || strings.Count(string(data), "run resumed") != 1 {
		t.Errorf("run.log after a resume: %v\n%s", err, data)
	}

	got := r.cmd(t, "run", r.start(t, "--restart", r.dir)...)
	if got.code != 0 || strings.Contains(got.stderr, "skipped: outputs-match") {
		t.Fatalf("--restart: exit %d\n%s", got.code, got.stderr)
	}
	if n := len(r.renders(t)) - rendered; n != 3 {
		t.Errorf("--restart rendered %d frames, want 3", n)
	}
	data, err = os.ReadFile(logPath)
	if err != nil || strings.Count(string(data), "run started") != 1 || strings.Contains(string(data), "run resumed") || string(data) != got.stderr {
		t.Errorf("run.log after --restart is not that run's alone: %v\n%s", err, data)
	}
}

func TestRunDirMovesTheStateAndTheLogs(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	dir := filepath.Join(t.TempDir(), "elsewhere", "run")
	first := r.cmd(t, "run", r.start(t, "--run-dir", dir, r.dir)...)
	if first.code != 0 {
		t.Fatalf("exit %d\n%s", first.code, first.stderr)
	}
	for _, name := range []string{"state.json", "run.log", filepath.Join("logs", "Render", "frame=1", "attempt-1.stdout.log"), filepath.Join("logs", "Render", "frame=1", "attempt-1.stderr.log")} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("--run-dir lacks %s: %v", name, err)
		}
	}
	if _, err := os.Stat(r.stateFile()); err == nil {
		t.Error("the default run directory holds a state although --run-dir was given")
	}
	// The same directory resumes; the default one has nothing to resume.
	again := r.cmd(t, "run", r.start(t, "--run-dir", dir, r.dir)...)
	if again.code != 0 || !strings.Contains(again.stderr, "5 skipped") {
		t.Errorf("a second run in the same --run-dir: exit %d\n%s", again.code, again.stderr)
	}
	if got := r.cmd(t, "resume", r.start(t, r.dir)...); got.code != 6 {
		t.Errorf("resume in the default directory: exit %d, want 6\n%s", got.code, got.stderr)
	}
}

func TestAnUnwritableRunDirIsAnEnvironmentError(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	plain := filepath.Join(t.TempDir(), "plain file")
	if err := os.WriteFile(plain, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := r.cmd(t, "run", r.start(t, "--run-dir", filepath.Join(plain, "run"), r.dir)...)
	if got.code != 7 || !strings.Contains(got.stderr, "run directory") {
		t.Errorf("exit %d, want 7\n%s", got.code, got.stderr)
	}
	if n := len(withoutProbes(teststub.ReadRecords(t, r.record))); n != 0 {
		t.Errorf("%d tools started without a run directory", n)
	}
}

func TestTheRunLogIsTheHumanLinesAndEachAttemptHasItsLogs(t *testing.T) {
	script := okScript()
	script.Stdout, script.Stderr = "rendering\n", "orender notice\n"
	r := newRunRig(t, "bundle", script, nil)
	got := r.cmd(t, "run", r.start(t, r.dir)...)
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	data, err := os.ReadFile(filepath.Join(r.dir, "run", "run.log"))
	if err != nil || string(data) != got.stderr {
		t.Errorf("run.log differs from the human lines on stderr (%v):\n%s\nwant\n%s", err, data, got.stderr)
	}
	logs := filepath.Join(r.dir, "run", "logs", "Render", "frame=1")
	stdout, _ := os.ReadFile(filepath.Join(logs, "attempt-1.stdout.log"))
	stderr, _ := os.ReadFile(filepath.Join(logs, "attempt-1.stderr.log"))
	if len(stdout) == 0 || len(stderr) == 0 || bytes.Equal(stdout, stderr) {
		t.Errorf("the two logs of an attempt: stdout %q, stderr %q", stdout, stderr)
	}
}

func TestAStateThatCannotBeReadAsksForARestart(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	if err := os.MkdirAll(filepath.Join(r.dir, "run"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.stateFile(), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := r.cmd(t, "run", r.start(t, r.dir)...)
	if got.code != 6 || !strings.Contains(got.stderr, "--restart") {
		t.Errorf("exit %d\n%s", got.code, got.stderr)
	}
	if got := r.cmd(t, "run", r.start(t, "--restart", r.dir)...); got.code != 0 {
		t.Errorf("--restart over a broken state: exit %d\n%s", got.code, got.stderr)
	}
}

func TestStatusShowsEachTaskItsAttemptsReasonAndOutputs(t *testing.T) {
	two := 2
	script := okScript()
	script.Cases = []teststub.Case{{Frame: &two, Script: teststub.Script{Exit: 255}}}
	r := newRunRig(t, "bundle", script, nil)
	if got := r.cmd(t, "run", r.start(t, "--retries", "0", r.dir)...); got.code != 4 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	before, _ := os.ReadFile(r.stateFile())
	got := r.cmd(t, "status", r.dir)
	if got.code != 0 || got.stderr != "" {
		t.Fatalf("status: exit %d\n%s", got.code, got.stderr)
	}
	for _, want := range []string{
		"Render/frame=1", "Render/frame=2", "Render/frame=3", "CompileShaders", "BakeTextures",
		"failed", "succeeded", "1 attempt", "exit_255", "output/shot.0001.tif", "generated/shaders/wood.rslo",
	} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("status lacks %q:\n%s", want, got.stdout)
		}
	}
	if after, _ := os.ReadFile(r.stateFile()); !bytes.Equal(after, before) {
		t.Error("status changed the state file")
	}

	js := r.cmd(t, "status", "--json", r.dir)
	if js.code != 0 || strings.Count(js.stdout, "\n") != 1 || strings.Contains(js.stdout, `\u003c`) {
		t.Fatalf("status --json: exit %d\n%q", js.code, js.stdout)
	}
	var state runstate.State
	if err := json.Unmarshal([]byte(js.stdout), &state); err != nil || len(state.Tasks) != 5 || state.Tasks["Render/frame=2"].State != runstate.TaskFailed ||
		state.Tasks["Render/frame=2"].Attempts[0].Reason != "exit_255" {
		t.Errorf("status --json: %v\n%s", err, js.stdout)
	}
}

func TestStatusListsTasksInNaturalOrder(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	state := runstate.New("0123456789abcdef0123456789abcdef", runstate.Identity{
		ManifestSHA256: fileSHA(t, filepath.Join(r.dir, bundle.ManifestFile)), TemplateSHA256: fileSHA(t, filepath.Join(r.dir, bundle.TemplateFile)), ParametersSHA256: "not compared by status",
	})
	for _, id := range []string{"Render/frame=10", "Render/frame=2", "Render/frame=1"} {
		state.Tasks[id] = runstate.TaskState{State: runstate.TaskQueued, Attempts: []runstate.Attempt{}, Outputs: []runstate.Output{}}
	}
	if err := runstate.NewFileStore(runstate.OSFS(), filepath.Join(r.dir, "run")).Save(state); err != nil {
		t.Fatal(err)
	}
	got := r.cmd(t, "status", r.dir)
	i1, i2, i10 := strings.Index(got.stdout, "frame=1\n"), strings.Index(got.stdout, "frame=2\n"), strings.Index(got.stdout, "frame=10\n")
	if got.code != 0 || i1 < 0 || !(i1 < i2 && i2 < i10) {
		t.Errorf("status: exit %d, frames 1, 2, 10 at %d, %d, %d\n%s", got.code, i1, i2, i10, got.stdout)
	}
}

func TestStatusIsRefusedWithoutAStateOrForAnotherBundle(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	for _, args := range [][]string{{r.dir}, {"--json", r.dir}} {
		got := r.cmd(t, "status", args...)
		if got.code != 6 || got.stdout != "" || !strings.Contains(got.stderr, "no saved state") {
			t.Errorf("status %v with no state: exit %d\nstdout %q\nstderr %s", args, got.code, got.stdout, got.stderr)
		}
	}
	if got := r.cmd(t, "run", r.start(t, "--run-dir", filepath.Join(t.TempDir(), "d"), r.dir)...); got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	other := newRunRig(t, "other", okScript(), func(o *bundle.CollectOptions) { o.Name = "another" })
	runDir := filepath.Join(t.TempDir(), "shared")
	if got := r.cmd(t, "run", r.start(t, "--run-dir", runDir, r.dir)...); got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	got := other.cmd(t, "status", "--run-dir", runDir, other.dir)
	if got.code != 6 || got.stdout != "" || !strings.Contains(got.stderr, "different run") {
		t.Errorf("status of another bundle: exit %d\nstdout %q\nstderr %s", got.code, got.stdout, got.stderr)
	}
	if got := r.cmd(t, "status", "--run-dir", runDir, r.dir); got.code != 0 || !strings.Contains(got.stdout, "Render/frame=1") {
		t.Errorf("status --run-dir: exit %d\n%s%s", got.code, got.stdout, got.stderr)
	}
}

func TestAWiderOrNarrowerRangeResumesTheSameRun(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	if got := r.cmd(t, "run", r.start(t, "--param", "Frames=1-2", r.dir)...); got.code != 0 {
		t.Fatalf("frames 1-2: exit %d\n%s", got.code, got.stderr)
	}
	first := r.loadState(t, filepath.Join(r.dir, bundle.RunDir))
	rendered := len(r.renders(t))

	// Wider: frames 1 and 2 are done and match, frame 3 is new.
	wider := r.cmd(t, "run", r.start(t, "--param", "Frames=1-3", r.dir)...)
	if wider.code != 0 || !strings.Contains(wider.stderr, "run resumed") || !strings.Contains(wider.stderr, "run succeeded: 1 succeeded, 0 failed, 0 cancelled, 4 skipped") {
		t.Fatalf("frames 1-3: exit %d\n%s", wider.code, wider.stderr)
	}
	if got := r.renders(t)[rendered:]; !slices.Equal(got, []int{3}) {
		t.Errorf("the wider run rendered frames %v, want only 3", got)
	}
	if state := r.loadState(t, filepath.Join(r.dir, bundle.RunDir)); state.RunID != first.RunID || len(state.Tasks) != 5 {
		t.Errorf("the wider run is another run, or lost tasks: id %s then %s, %d tasks", first.RunID, state.RunID, len(state.Tasks))
	}

	// Narrower: only frame 2 is asked for, and nothing is left to do.
	rendered = len(r.renders(t))
	narrower := r.cmd(t, "run", r.start(t, "--param", "Frames=2", r.dir)...)
	if narrower.code != 0 || !strings.Contains(narrower.stderr, "run succeeded: 0 succeeded, 0 failed, 0 cancelled, 3 skipped") {
		t.Fatalf("frame 2: exit %d\n%s", narrower.code, narrower.stderr)
	}
	if got := len(r.renders(t)); got != rendered {
		t.Errorf("the narrower run rendered %d frames, want none", got-rendered)
	}
	if strings.Contains(narrower.stderr, "frame=1") || strings.Contains(narrower.stderr, "frame=3") {
		t.Errorf("the narrower run says something of the frames that left the range:\n%s", narrower.stderr)
	}
	// The record of the frames that left the range stays, and status shows every recorded frame.
	state := r.loadState(t, filepath.Join(r.dir, bundle.RunDir))
	for _, id := range []string{"Render/frame=1", "Render/frame=3"} {
		if task := state.Tasks[id]; task.State != runstate.TaskSucceeded || len(task.Outputs) == 0 {
			t.Errorf("%s = %+v: its record was not kept", id, task)
		}
	}
	if got := r.cmd(t, "status", r.dir); got.code != 0 || !strings.Contains(got.stdout, "Render/frame=1") || !strings.Contains(got.stdout, "Render/frame=3") {
		t.Errorf("status: exit %d\n%s", got.code, got.stdout)
	}
}

func TestAttemptNumbersContinueOnResumeAndTheEarlierLogsStayAsTheyWere(t *testing.T) {
	two := 2
	failing := func(attempt int) teststub.Case {
		return teststub.Case{Frame: &two, Attempt: attempt, Script: teststub.Script{Exit: 255, Stderr: "failure of start " + string(rune('0'+attempt)) + "\n"}}
	}
	script := okScript()
	script.CounterDir = t.TempDir()
	script.Cases = []teststub.Case{failing(1), failing(2), failing(3)}
	r := newRunRig(t, "bundle", script, nil)
	if got := r.cmd(t, "run", r.start(t, "--retries", "1", r.dir)...); got.code != 4 {
		t.Fatalf("first run: exit %d\n%s", got.code, got.stderr)
	}
	logs := filepath.Join(r.dir, "run", "logs", "Render", "frame=2")
	kept := map[string][]byte{}
	for _, name := range []string{"attempt-1.stdout.log", "attempt-1.stderr.log", "attempt-2.stdout.log", "attempt-2.stderr.log"} {
		data, err := os.ReadFile(filepath.Join(logs, name))
		if err != nil || (strings.HasSuffix(name, "stderr.log") && len(data) == 0) {
			t.Fatalf("%s: %q, %v", name, data, err)
		}
		kept[name] = data
	}

	got := r.cmd(t, "resume", r.start(t, "--retries", "1", r.dir)...)
	if got.code != 0 {
		t.Fatalf("resume: exit %d\n%s", got.code, got.stderr)
	}
	// Start 3 fails and start 4 works: attempts 3 and 4 of the task, with a budget of its own.
	for _, want := range []string{"attempt 3 of 4", "attempt 4 of 4", "will retry (frame 2, attempt 3"} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, got.stderr)
		}
	}
	for name, want := range kept {
		if data, err := os.ReadFile(filepath.Join(logs, name)); err != nil || !bytes.Equal(data, want) {
			t.Errorf("%s changed on resume: %q, %v, want %q", name, data, err, want)
		}
	}
	for _, name := range []string{"attempt-3.stdout.log", "attempt-3.stderr.log", "attempt-4.stdout.log", "attempt-4.stderr.log"} {
		if _, err := os.Stat(filepath.Join(logs, name)); err != nil {
			t.Errorf("the resume did not write %s: %v", name, err)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(logs, "attempt-3.stderr.log")); !strings.Contains(string(data), "failure of start 3") {
		t.Errorf("attempt-3.stderr.log = %q", data)
	}
	task := r.loadState(t, filepath.Join(r.dir, "run")).Tasks["Render/frame=2"]
	var numbers []int
	for _, a := range task.Attempts {
		numbers = append(numbers, a.N)
	}
	if task.State != runstate.TaskSucceeded || !slices.Equal(numbers, []int{1, 2, 3, 4}) {
		t.Errorf("frame 2 = %+v, attempts %v, want 1 to 4", task.State, numbers)
	}
	if got := r.cmd(t, "status", r.dir); !strings.Contains(got.stdout, "4 attempts") {
		t.Errorf("status:\n%s", got.stdout)
	}
}
