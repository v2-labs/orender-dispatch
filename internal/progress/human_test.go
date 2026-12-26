package progress

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func ptr[T any](v T) *T { return &v }

func lines(t *testing.T, out string) []string {
	t.Helper()
	if out == "" {
		return nil
	}
	if !strings.HasSuffix(out, "\n") {
		t.Fatalf("the output does not end with a newline: %q", out)
	}
	return strings.Split(strings.TrimSuffix(out, "\n"), "\n")
}

func TestHumanWritesOneLinePerEvent(t *testing.T) {
	start := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	result := &Result{Reason: "exit_255", ExitCode: ptr(255), LauncherExitCode: ptr(22), Files: []string{}, Started: Time(start), Ended: Time(start.Add(time.Second)), DurationMS: 1000}
	missing := &Result{Reason: "missing_output", ExitCode: ptr(0), LauncherExitCode: ptr(25), Files: []string{"output/shot.0003.tif"}}
	signalled := &Result{Reason: "signal", Signal: ptr("SIGSEGV"), LauncherExitCode: ptr(24), Files: []string{}}
	tests := []struct {
		name  string
		event Event
		want  []string // every one must be in the line
	}{
		{"run started", &RunEvent{State: StateStarted, Bundle: "/b/job", Processes: 2, Threads: 2, TasksTotal: 6}, []string{"run", "started", "/b/job", "6 tasks", "2 processes", "2 threads"}},
		{"run resumed", &RunEvent{State: StateStarted, Bundle: "/b/job", Resumed: true, TasksTotal: 6}, []string{"resumed"}},
		{"run succeeded", &RunEvent{State: StateSucceeded, Counts: &Counts{Succeeded: 5, Skipped: 1}, DurationMS: ptr(int64(1500)), ExitCode: ptr(0)}, []string{"run", "succeeded", "5 succeeded", "1 skipped", "1.5s", "exit 0"}},
		{"run failed", &RunEvent{State: StateFailed, Counts: &Counts{Succeeded: 3, Failed: 1, Cancelled: 2}, DurationMS: ptr(int64(90)), ExitCode: ptr(4)}, []string{"run", "failed", "1 failed", "2 cancelled", "exit 4"}},
		{"run cancelled", &RunEvent{State: StateCancelled, Counts: &Counts{Cancelled: 4}, ExitCode: ptr(5)}, []string{"run", "cancelled", "exit 5"}},
		{"step queued", &StepEvent{Step: "Render", State: StateQueued, TasksTotal: 3}, []string{"step Render", "queued", "3 tasks"}},
		{"step failed", &StepEvent{Step: "Render", State: StateFailed, Reason: "a task failed"}, []string{"step Render", "failed", "a task failed"}},
		{"task queued", &TaskEvent{Step: "Render", TaskID: "Render/frame=2", Frames: []int{2}, State: StateQueued}, []string{"Render/frame=2", "queued"}},
		{"task started", &TaskEvent{Step: "Render", TaskID: "Render/frame=2", Frames: []int{2}, State: StateStarted, Attempt: 1, MaxAttempts: 3, Logs: &Logs{Stdout: "logs/Render/frame=2/attempt-1.stdout.log", Stderr: "logs/Render/frame=2/attempt-1.stderr.log"}}, []string{"Render/frame=2", "started", "attempt 1 of 3"}},
		{"task retried", &TaskEvent{Step: "Render", TaskID: "Render/frame=2", Frames: []int{2}, State: StateRetried, Attempt: 1, Result: result, BackoffMS: ptr(int64(2000))}, []string{"Render/frame=2", "retry", "attempt 1", "exit_255", "2s"}},
		{"task succeeded", &TaskEvent{Step: "Render", TaskID: "Render/frame=2", Frames: []int{2}, State: StateSucceeded, Attempt: 2, Result: &Result{Reason: "ok", ExitCode: ptr(0), LauncherExitCode: ptr(0), Files: []string{}, DurationMS: 1200}}, []string{"Render/frame=2", "succeeded", "attempt 2"}},
		{"task failed with a code", &TaskEvent{Step: "Render", TaskID: "Render/frame=2", Frames: []int{2}, State: StateFailed, Attempt: 3, Result: result}, []string{"Render/frame=2", "failed", "frame 2", "attempt 3", "exit_255", "exit code 255"}},
		{"task failed with a missing file", &TaskEvent{Step: "Render", TaskID: "Render/frame=3", Frames: []int{3}, State: StateFailed, Attempt: 1, Result: missing}, []string{"frame 3", "attempt 1", "missing_output", "output/shot.0003.tif"}},
		{"task failed by a signal", &TaskEvent{Step: "Render", TaskID: "Render/frame=4", Frames: []int{4}, State: StateFailed, Attempt: 1, Result: signalled}, []string{"frame 4", "signal", "SIGSEGV"}},
		{"a pre-step task has no frame", &TaskEvent{Step: "CompileShaders", TaskID: "CompileShaders", Frames: []int{}, State: StateFailed, Attempt: 1, Result: &Result{Reason: "exit_1", ExitCode: ptr(1), Files: []string{}}}, []string{"CompileShaders", "failed", "attempt 1", "exit_1"}},
		{"task cancelled before it started", &TaskEvent{Step: "Render", TaskID: "Render/frame=5", Frames: []int{5}, State: StateCancelled, Reason: "dependency-failed"}, []string{"Render/frame=5", "cancelled", "dependency-failed"}},
		{"task cancelled while running", &TaskEvent{Step: "Render", TaskID: "Render/frame=5", Frames: []int{5}, State: StateCancelled, Attempt: 1, Result: &Result{Reason: "cancelled", Files: []string{}}, Reason: "user-cancelled"}, []string{"cancelled", "attempt 1", "user-cancelled"}},
		{"task skipped", &TaskEvent{Step: "Render", TaskID: "Render/frame=1", Frames: []int{1}, State: StateSkipped, Reason: "outputs-match"}, []string{"Render/frame=1", "skipped", "outputs-match"}},
		{"warning", &WarningEvent{Code: WarnVersionMismatch, Message: "installed openRender 1.1.0 differs from the bundle's 1.0.0", Details: map[string]string{"installed": "1.1.0", "manifest": "1.0.0"}}, []string{"warning", "installed openRender 1.1.0 differs from the bundle's 1.0.0"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			NewHuman(&buf).Emit(tc.event)
			got := lines(t, buf.String())
			if len(got) != 1 {
				t.Fatalf("%d lines, want 1: %q", len(got), buf.String())
			}
			for _, part := range tc.want {
				if !strings.Contains(got[0], part) {
					t.Errorf("the line %q lacks %q", got[0], part)
				}
			}
		})
	}
}

func TestHumanLinesCarryNoJSONAndNoTrailingSpace(t *testing.T) {
	var buf bytes.Buffer
	h := NewHuman(&buf)
	h.Emit(&RunEvent{State: StateStarted, Bundle: "b"})
	h.Emit(&WarningEvent{Code: WarnOversubscribed, Message: "m"})
	for _, line := range lines(t, buf.String()) {
		if strings.HasPrefix(line, "{") || strings.HasSuffix(line, " ") {
			t.Errorf("line %q", line)
		}
	}
}

func TestHumanIsSafeForConcurrentUse(t *testing.T) {
	var buf bytes.Buffer
	h := NewHuman(&buf)
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.Emit(&TaskEvent{Step: "Render", TaskID: fmt.Sprintf("Render/frame=%d", i), Frames: []int{i}, State: StateQueued})
		}()
	}
	wg.Wait()
	if got := lines(t, buf.String()); len(got) != 50 {
		t.Fatalf("%d lines, want 50", len(got))
	}
	for _, line := range lines(t, buf.String()) {
		if !strings.Contains(line, "Render/frame=") || strings.Count(line, "Render/frame=") != 1 {
			t.Errorf("an interleaved line: %q", line)
		}
	}
}

func TestEventKinds(t *testing.T) {
	for want, e := range map[string]Event{"run": &RunEvent{}, "step": &StepEvent{}, "task": &TaskEvent{}, "warning": &WarningEvent{}} {
		if e.Kind() != want {
			t.Errorf("%T.Kind() = %q, want %q", e, e.Kind(), want)
		}
	}
}

// TestEventsAreShapedForTheSchema pins the encoding that the JSON emitter of a later phase and
// contracts/progress-events.schema.json rely on: a result's nullable fields are null, not
// omitted, its files are an array, and times carry milliseconds in UTC.
func TestEventsAreShapedForTheSchema(t *testing.T) {
	at := time.Date(2026, 12, 17, 10, 0, 3, 5_000_000, time.FixedZone("x", 3600))
	e := &TaskEvent{Step: "Render", TaskID: "Render/frame=1", Frames: []int{1}, State: StateRetried, Attempt: 1,
		Result:    &Result{Reason: "exit_255", ExitCode: ptr(255), LauncherExitCode: ptr(22), Files: []string{}, Started: Time(at), Ended: Time(at), DurationMS: 5},
		BackoffMS: ptr(int64(2000))}
	data, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"step":"Render","task_id":"Render/frame=1","frames":[1],"state":"retried","attempt":1,` +
		`"result":{"reason":"exit_255","exit_code":255,"signal":null,"launcher_exit_code":22,"files":[],` +
		`"started":"2026-12-17T09:00:03.005Z","ended":"2026-12-17T09:00:03.005Z","duration_ms":5},"backoff_ms":2000}`
	if string(data) != want {
		t.Errorf("encoding\n got %s\nwant %s", data, want)
	}
	pre, _ := json.Marshal(&TaskEvent{Step: "S", TaskID: "S", Frames: []int{}, State: StateQueued})
	if string(pre) != `{"step":"S","task_id":"S","frames":[],"state":"queued"}` {
		t.Errorf("a queued pre-step task encodes as %s", pre)
	}
}
