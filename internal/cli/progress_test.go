package cli_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/bundle"
	"github.com/v2-labs/orender-dispatch/internal/cli"
	"github.com/v2-labs/orender-dispatch/internal/progress"
	"github.com/v2-labs/orender-dispatch/internal/schemacheck"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// event is one line of the JSON stream, decoded.
type event map[string]any

func (e event) str(key string) string { s, _ := e[key].(string); return s }

// pair is "kind/state" of an event, or the kind alone for a warning.
func (e event) pair() string {
	if s := e.str("state"); s != "" {
		return e.str("kind") + "/" + s
	}
	return e.str("kind")
}

// stream is what a run with --progress json wrote.
type stream struct {
	events []event
	lines  []string
}

// readStream validates every line of stdout against the embedded schema and returns the events.
// It fails when stdout holds no line (a stream that passes because it is empty proves nothing),
// holds anything but a JSON object per line, or breaks the sequence.
func readStream(t *testing.T, stdout string) stream {
	t.Helper()
	schema, err := schemacheck.Compile(progress.Schema())
	if err != nil {
		t.Fatalf("Compile(the embedded schema): %v", err)
	}
	if stdout == "" {
		t.Fatal("stdout is empty: no event was read")
	}
	if !strings.HasSuffix(stdout, "\n") {
		t.Fatalf("stdout does not end with a newline: %q", stdout)
	}
	var s stream
	for i, line := range strings.Split(strings.TrimSuffix(stdout, "\n"), "\n") {
		if !strings.HasPrefix(line, "{") {
			t.Fatalf("stdout line %d is not a JSON object: %q", i+1, line)
		}
		if err := schema.Validate([]byte(line)); err != nil {
			t.Fatalf("stdout line %d does not validate: %v\n%s", i+1, err, line)
		}
		var e event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		if e["seq"] != float64(i+1) {
			t.Fatalf("stdout line %d has seq %v, want %d", i+1, e["seq"], i+1)
		}
		if e["version"] != "1.0.0" {
			t.Errorf("stdout line %d has version %v", i+1, e["version"])
		}
		if e["state"] == "progress" {
			t.Errorf("a progress task event was emitted: %s", line)
		}
		s.events = append(s.events, e)
		s.lines = append(s.lines, line)
	}
	return s
}

// kinds are the distinct kinds of the stream, sorted.
func (s stream) kinds() []string {
	seen := map[string]bool{}
	for _, e := range s.events {
		seen[e.str("kind")] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s stream) has(pair string) bool {
	return slices.ContainsFunc(s.events, func(e event) bool { return e.pair() == pair })
}

// where returns the events of one pair.
func (s stream) where(pair string) []event {
	var out []event
	for _, e := range s.events {
		if e.pair() == pair {
			out = append(out, e)
		}
	}
	return out
}

// expect checks the kinds of the stream and that each pair occurs.
func (s stream) expect(t *testing.T, kinds []string, pairs ...string) {
	t.Helper()
	if got := s.kinds(); !slices.Equal(got, kinds) {
		t.Errorf("event kinds %v, want %v", got, kinds)
	}
	for _, p := range pairs {
		if !s.has(p) {
			t.Errorf("no %s event in the stream", p)
		}
	}
}

// checkStderrIsText requires that stderr holds text, and no JSON object (FR-041).
func checkStderrIsText(t *testing.T, stderr string) {
	t.Helper()
	read := 0
	for _, line := range strings.Split(strings.TrimSuffix(stderr, "\n"), "\n") {
		if line == "" {
			continue
		}
		read++
		if strings.HasPrefix(line, "{") || strings.HasPrefix(line, "[") || json.Valid([]byte(line)) {
			t.Errorf("stderr holds a line that is JSON: %q", line)
		}
	}
	if read == 0 {
		t.Error("stderr is empty: the human text goes there in both modes")
	}
}

// jsonRun is run or resume with --progress json over the rig.
func (r *runRig) jsonRun(t *testing.T, name string, own ...string) (outcome, stream) {
	t.Helper()
	got := r.cmd(t, name, r.start(t, append([]string{"--progress", "json"}, append(own, r.dir)...)...)...)
	checkStderrIsText(t, got.stderr)
	return got, readStream(t, got.stdout)
}

func TestProgressJSONOfASuccessfulRun(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	got, s := r.jsonRun(t, "run")
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	s.expect(t, []string{"run", "step", "task"},
		"run/started", "run/succeeded", "step/queued", "step/started", "step/succeeded",
		"task/queued", "task/started", "task/succeeded")
	if len(s.where("task/succeeded")) != 5 {
		t.Errorf("%d tasks succeeded, want 5 (two pre-steps and three frames)", len(s.where("task/succeeded")))
	}
	// The run id of the stream is the run's, as the state file keeps it.
	state := r.loadState(t, filepath.Join(r.dir, bundle.RunDir))
	for _, e := range s.events {
		if e.str("run_id") != state.RunID || state.RunID == "" {
			t.Fatalf("run_id %q, want the state's %q", e.str("run_id"), state.RunID)
		}
	}
	start := s.where("run/started")[0]
	if start["resumed"] != false || start["tasks_total"] != float64(5) || start["bundle"] != r.dir {
		t.Errorf("run started: %v", start)
	}
	end := s.where("run/succeeded")[0]
	if end["exit_code"] != float64(0) || end["counts"].(map[string]any)["succeeded"] != float64(5) {
		t.Errorf("run succeeded: %v", end)
	}
	// A pre-step has no frame: its list is empty, an array and never null.
	preSteps := 0
	for _, e := range s.where("task/started") {
		frames, ok := e["frames"].([]any)
		if !ok {
			t.Fatalf("frames is not an array: %v", e)
		}
		if len(frames) == 0 {
			preSteps++
		}
	}
	if preSteps != 2 {
		t.Errorf("%d started tasks with no frame, want the 2 pre-steps", preSteps)
	}
}

func TestProgressJSONOfARetryThenSuccess(t *testing.T) {
	two := 2
	script := okScript()
	script.CounterDir = t.TempDir()
	script.Cases = []teststub.Case{{Frame: &two, Attempt: 1, Script: teststub.Script{Exit: 255}}}
	r := newRunRig(t, "bundle", script, nil)
	got, s := r.jsonRun(t, "run", "--retries", "1")
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	s.expect(t, []string{"run", "step", "task"}, "task/retried", "task/succeeded", "run/succeeded")
	retried := s.where("task/retried")
	if len(retried) != 1 {
		t.Fatalf("%d retried events, want 1", len(retried))
	}
	e := retried[0]
	result := e["result"].(map[string]any)
	if e.str("task_id") != "Render/frame=2" || e["attempt"] != float64(1) || e["backoff_ms"] != float64(2000) ||
		result["reason"] != "exit_255" || result["exit_code"] != float64(255) {
		t.Errorf("retried: %v", e)
	}
	var attempts []float64
	for _, started := range s.where("task/started") {
		if started.str("task_id") == "Render/frame=2" {
			attempts = append(attempts, started["attempt"].(float64))
			if started["max_attempts"] != float64(2) {
				t.Errorf("max_attempts %v, want 2 (the first attempt and one retry)", started["max_attempts"])
			}
		}
	}
	if !slices.Equal(attempts, []float64{1, 2}) {
		t.Errorf("frame 2 started with attempts %v, want [1 2]", attempts)
	}
}

func TestProgressJSONOfAPermanentFailureCarriesWhatWentWrong(t *testing.T) {
	two := 2
	tests := []struct {
		name   string
		script teststub.Script
		reason string
		exit   any // the result's exit_code
		files  []any
	}{
		{"exit 255", teststub.Script{Exit: 255}, "exit_255", float64(255), nil},
		{"a missing output", teststub.Script{NoWrites: true}, "missing_output", float64(0), []any{"output/shot.0002.tif"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			script := okScript()
			script.Cases = []teststub.Case{{Frame: &two, Script: tc.script}}
			r := newRunRig(t, "bundle", script, nil)
			got, s := r.jsonRun(t, "run", "--retries", "0")
			if got.code != 4 {
				t.Fatalf("exit %d, want 4\n%s", got.code, got.stderr)
			}
			s.expect(t, []string{"run", "step", "task"}, "task/failed", "step/failed", "run/failed")
			failed := s.where("task/failed")
			if len(failed) != 1 {
				t.Fatalf("%d failed events, want 1", len(failed))
			}
			e := failed[0]
			frames, _ := e["frames"].([]any)
			if !slices.Equal(frames, []any{float64(2)}) || e["attempt"] != float64(1) || e.str("task_id") != "Render/frame=2" {
				t.Errorf("the failed event does not name its frame and attempt: %v", e)
			}
			result := e["result"].(map[string]any)
			if result["reason"] != tc.reason || result["exit_code"] != tc.exit {
				t.Errorf("result %v, want the reason %s and the exit code %v", result, tc.reason, tc.exit)
			}
			for _, key := range []string{"started", "ended", "duration_ms", "launcher_exit_code", "signal", "files"} {
				if _, ok := result[key]; !ok {
					t.Errorf("the result has no %q: %v", key, result)
				}
			}
			if tc.files != nil && !slices.Equal(result["files"].([]any), tc.files) {
				t.Errorf("files %v, want %v", result["files"], tc.files)
			}
			end := s.where("run/failed")[0]
			if end["exit_code"] != float64(4) || end["counts"].(map[string]any)["failed"] != float64(1) {
				t.Errorf("run failed: %v", end)
			}
		})
	}
}

func TestProgressJSONOfACancellation(t *testing.T) {
	one := func(n int) teststub.Case {
		return teststub.Case{Frame: &n, Script: teststub.Script{Hang: true, HangSeconds: 30}}
	}
	r := newRunRig(t, "bundle", teststub.Script{WriteManifestOutputs: true, Cases: []teststub.Case{one(1), one(2), one(3)}}, nil)
	signals := make(chan os.Signal, 1)
	deps := r.deps()
	deps.Notify = func(...os.Signal) (<-chan os.Signal, func()) { return signals, func() {} }
	go func() {
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			for _, rec := range withoutProbes(readRecordsQuietly(r.record)) {
				if len(rec.Argv) > 0 && rec.Argv[0] == "orender" {
					signals <- syscall.SIGINT
					return
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	var stdout, stderr bytes.Buffer
	args := append([]string{"--progress", "json", "--grace", "1s"}, append(r.start(t), r.dir)...)
	code := runMain(deps, &stdout, &stderr, append([]string{"run"}, args...))
	if code != 5 {
		t.Fatalf("exit %d, want 5\n%s", code, stderr.String())
	}
	checkStderrIsText(t, stderr.String())
	s := readStream(t, stdout.String())
	s.expect(t, []string{"run", "step", "task"}, "task/cancelled", "run/cancelled")
	end := s.where("run/cancelled")[0]
	if end["exit_code"] != float64(5) {
		t.Errorf("run cancelled: %v", end)
	}
	for _, e := range s.where("task/cancelled") {
		switch e.str("reason") {
		case "user-cancelled":
			// It had started: its attempt and its result are there.
			if e["attempt"] == nil || e["result"] == nil {
				t.Errorf("a cancelled task that had started lacks its attempt or result: %v", e)
			}
		case "run-cancelled", "dependency-failed":
		default:
			t.Errorf("a cancelled task with the reason %q: %v", e.str("reason"), e)
		}
	}
	if len(s.where("task/cancelled")) == 0 {
		t.Error("no task was cancelled")
	}
}

func TestProgressJSONOfAResumeThatSkipsTheTasksDone(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	if first := r.cmd(t, "run", r.start(t, r.dir)...); first.code != 0 {
		t.Fatalf("the first run: exit %d\n%s", first.code, first.stderr)
	}
	got, s := r.jsonRun(t, "resume")
	if got.code != 0 {
		t.Fatalf("resume: exit %d\n%s", got.code, got.stderr)
	}
	s.expect(t, []string{"run", "step", "task"}, "run/started", "task/skipped", "run/succeeded")
	if n := len(s.where("task/skipped")); n != 5 {
		t.Errorf("%d tasks skipped, want 5", n)
	}
	for _, e := range s.where("task/skipped") {
		if e.str("reason") != "outputs-match" {
			t.Errorf("skipped: %v", e)
		}
	}
	if s.where("run/started")[0]["resumed"] != true {
		t.Errorf("the run did not say it resumed: %v", s.where("run/started")[0])
	}
	if s.has("task/started") {
		t.Error("a task started although every one was done")
	}
	if c := s.where("run/succeeded")[0]["counts"].(map[string]any); c["skipped"] != float64(5) || c["succeeded"] != float64(0) {
		t.Errorf("counts %v", c)
	}
}

func TestProgressJSONOfAVersionWarning(t *testing.T) {
	t.Run("a version that differs", func(t *testing.T) {
		r := newRunRig(t, "bundle", teststub.Script{WriteManifestOutputs: true, Version: "1.1.0"}, nil)
		got, s := r.jsonRun(t, "run")
		if got.code != 0 {
			t.Fatalf("exit %d\n%s", got.code, got.stderr)
		}
		s.expect(t, []string{"run", "step", "task", "warning"}, "warning")
		warnings := s.where("warning")
		if len(warnings) != 1 {
			t.Fatalf("%d warnings, want 1", len(warnings))
		}
		w := warnings[0]
		details, _ := w["details"].(map[string]any)
		if w.str("code") != "openrender_version_mismatch" || details["installed"] != "1.1.0" || details["manifest"] != "1.0.0" {
			t.Errorf("warning: %v", w)
		}
		if !strings.Contains(got.stderr, w.str("message")) || w.str("message") == "" {
			t.Errorf("the message %q is not the text of stderr:\n%s", w.str("message"), got.stderr)
		}
	})
	t.Run("a version that cannot be read", func(t *testing.T) {
		r := newRunRig(t, "bundle", okScript(), nil)
		deps := r.deps()
		deps.Runner = failingRunner{}
		var stdout, stderr bytes.Buffer
		code := runMain(deps, &stdout, &stderr, append([]string{"run", "--progress", "json"}, append(r.start(t), r.dir)...))
		if code != 0 {
			t.Fatalf("exit %d\n%s", code, stderr.String())
		}
		checkStderrIsText(t, stderr.String())
		s := readStream(t, stdout.String())
		s.expect(t, []string{"run", "step", "task", "warning"}, "warning")
		w := s.where("warning")[0]
		details, _ := w["details"].(map[string]any)
		if w.str("code") != "openrender_version_unreadable" || !strings.Contains(fmt.Sprint(details["cause"]), "exited with status 3") ||
			!strings.HasPrefix(w.str("message"), "could not read the openRender version: ") {
			t.Errorf("warning: %v", w)
		}
	})
}

func TestWithoutProgressTheOutputIsHumanText(t *testing.T) {
	for _, args := range [][]string{nil, {"--progress", "human"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			r := newRunRig(t, "bundle", okScript(), nil)
			got := r.cmd(t, "run", r.start(t, append(args, r.dir)...)...)
			if got.code != 0 {
				t.Fatalf("exit %d\n%s", got.code, got.stderr)
			}
			if got.stdout != "" {
				t.Errorf("stdout holds %q: the text goes to stderr", got.stdout)
			}
			for _, want := range []string{"run started:", "task Render/frame=1 succeeded", "run succeeded: 5 succeeded"} {
				if !strings.Contains(got.stderr, want) {
					t.Errorf("stderr lacks %q:\n%s", want, got.stderr)
				}
			}
			for _, line := range strings.Split(strings.TrimSpace(got.stderr), "\n") {
				if strings.HasPrefix(line, "{") {
					t.Errorf("a JSON line in the human output: %q", line)
				}
			}
		})
	}
}

func TestAnUnknownProgressValueIsAUsageErrorAndStartsNothing(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	for _, value := range []string{"xml", "JSON", ""} {
		got := r.cmd(t, "run", r.start(t, "--progress", value, r.dir)...)
		if got.code != 2 {
			t.Errorf("--progress %q: exit %d, want 2\n%s", value, got.code, got.stderr)
		}
		if got.stdout != "" || !strings.Contains(got.stderr, "--progress") {
			t.Errorf("--progress %q: stdout %q, stderr %q", value, got.stdout, got.stderr)
		}
	}
	if n := len(teststub.ReadRecords(t, r.record)); n != 0 {
		t.Errorf("%d tools started for a refused option", n)
	}
	if _, err := os.Stat(r.stateFile()); err == nil {
		t.Error("a refused option left a state file")
	}
	if got := r.cmd(t, "resume", r.start(t, "--progress", "xml", r.dir)...); got.code != 2 {
		t.Errorf("resume --progress xml: exit %d, want 2", got.code)
	}
}

func TestSchemaProgressEventsPrintsTheEmbeddedBytes(t *testing.T) {
	r := newRunRig(t, "bundle", okScript(), nil)
	got := r.cmd(t, "schema", "progress-events")
	if got.code != 0 {
		t.Fatalf("exit %d\n%s", got.code, got.stderr)
	}
	want := progress.Schema()
	if len(want) == 0 {
		t.Fatal("the embedded schema is empty")
	}
	if got.stdout != string(want) {
		t.Errorf("stdout (%d bytes) is not the embedded schema (%d bytes)", len(got.stdout), len(want))
	}
	if got.stderr != "" {
		t.Errorf("stderr: %q", got.stderr)
	}
	for _, args := range [][]string{{"schema"}, {"schema", "other"}, {"schema", "progress-events", "extra"}} {
		if bad := r.cmd(t, args[0], args[1:]...); bad.code != 2 {
			t.Errorf("%v: exit %d, want 2", args, bad.code)
		}
	}
}

// runMain runs the command line over deps, with the streams captured, and returns the exit code.
func runMain(deps cli.Deps, stdout, stderr *bytes.Buffer, args []string) int {
	streams := cli.Streams{In: strings.NewReader(""), Out: stdout, Err: stderr}
	return cli.Main(append([]string{"orender-dispatch"}, args...), streams, deps)
}
