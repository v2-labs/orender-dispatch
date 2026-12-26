package progress

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/schemacheck"
)

// The names of the fields, written out from contracts/progress-events.md and never taken from
// the code under test.
func commonKeys() []string {
	return []string{"schema", "version", "seq", "time", "run_id", "kind"}
}

// publishedSchema compiles the embedded schema, the one the events are validated against.
func publishedSchema(t testing.TB) *schemacheck.Schema {
	t.Helper()
	s, err := schemacheck.Compile(Schema())
	if err != nil {
		t.Fatalf("Compile(the published schema): %v", err)
	}
	return s
}

// clock is a fixed time in a zone other than UTC, with more than milliseconds in it.
func clock() time.Time {
	return time.Date(2026, 12, 17, 12, 0, 0, 123_456_789, time.FixedZone("UTC+2", 2*3600))
}

func newJSON(runID string) (*JSONLines, *bytes.Buffer) {
	var buf bytes.Buffer
	return NewJSONLines(&buf, runID, clock), &buf
}

// decodeLines reads every line of out as a JSON object and requires at least one.
func decodeLines(t testing.TB, out string) []map[string]any {
	t.Helper()
	if out == "" {
		t.Fatal("the stream is empty: no event was read")
	}
	if !strings.HasSuffix(out, "\n") {
		t.Fatalf("the stream does not end with a newline: %q", out)
	}
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("a line is not a JSON object: %q: %v", line, err)
		}
		events = append(events, m)
	}
	return events
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// resultOf is how an attempt ended, for the events that carry one.
func resultOf(reason string, exit *int, launcher *int) *Result {
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 10_000_000, time.UTC)
	return &Result{Reason: reason, ExitCode: exit, Signal: nil, LauncherExitCode: launcher, Files: []string{}, Started: Time(t0), Ended: Time(t0.Add(2990 * time.Millisecond)), DurationMS: 2990}
}

// eventCase is one event of every kind and state, with the fields the contract lists for it.
type eventCase struct {
	name  string
	event Event
	keys  []string // the fields besides the common ones
}

func allEvents() []eventCase {
	failed := resultOf("exit_255", ptr(255), ptr(22))
	logs := &Logs{Stdout: "logs/Render/frame=1/attempt-1.stdout.log", Stderr: "logs/Render/frame=1/attempt-1.stderr.log"}
	counts := &Counts{Succeeded: 2, Failed: 1, Cancelled: 0, Skipped: 1}
	task := func(state string, mutate func(*TaskEvent)) Event {
		e := &TaskEvent{Step: "Render", TaskID: "Render/frame=1", Frames: []int{1}, State: state}
		mutate(e)
		return e
	}
	return []eventCase{
		{"run started", &RunEvent{State: StateStarted, Bundle: "/tmp/b", Processes: 2, Threads: 2, TasksTotal: 3}, []string{"state", "bundle", "resumed", "processes", "threads", "tasks_total"}},
		{"run started again", &RunEvent{State: StateStarted, Bundle: "/tmp/b", Resumed: true, Processes: 1, Threads: 1, TasksTotal: 3}, []string{"state", "bundle", "resumed", "processes", "threads", "tasks_total"}},
		{"run started with no task", &RunEvent{State: StateStarted, Bundle: "/tmp/b", Processes: 1, Threads: 1}, []string{"state", "bundle", "resumed", "processes", "threads", "tasks_total"}},
		{"run succeeded", &RunEvent{State: StateSucceeded, Counts: counts, DurationMS: ptr(int64(1500)), ExitCode: ptr(0)}, []string{"state", "counts", "duration_ms", "exit_code"}},
		{"run failed", &RunEvent{State: StateFailed, Counts: counts, DurationMS: ptr(int64(0)), ExitCode: ptr(4)}, []string{"state", "counts", "duration_ms", "exit_code"}},
		{"run cancelled", &RunEvent{State: StateCancelled, Counts: &Counts{}, DurationMS: ptr(int64(90)), ExitCode: ptr(5)}, []string{"state", "counts", "duration_ms", "exit_code"}},
		{"step queued", &StepEvent{Step: "Render", State: StateQueued, TasksTotal: 3}, []string{"step", "state", "tasks_total"}},
		{"step queued with no task", &StepEvent{Step: "Render", State: StateQueued}, []string{"step", "state", "tasks_total"}},
		{"step started", &StepEvent{Step: "Render", State: StateStarted}, []string{"step", "state"}},
		{"step succeeded", &StepEvent{Step: "Render", State: StateSucceeded}, []string{"step", "state"}},
		{"step failed", &StepEvent{Step: "Render", State: StateFailed, Reason: "task Render/frame=2 failed: exit_255"}, []string{"step", "state", "reason"}},
		{"step cancelled", &StepEvent{Step: "Render", State: StateCancelled, Reason: "run-cancelled"}, []string{"step", "state", "reason"}},
		{"task queued", task(StateQueued, func(*TaskEvent) {}), []string{"step", "task_id", "frames", "state"}},
		{"task queued of a pre-step has an empty list of frames", &TaskEvent{Step: "CompileShaders", TaskID: "CompileShaders", State: StateQueued}, []string{"step", "task_id", "frames", "state"}},
		{"task started", task(StateStarted, func(e *TaskEvent) { e.Attempt, e.MaxAttempts, e.Logs = 1, 3, logs }), []string{"step", "task_id", "frames", "state", "attempt", "max_attempts", "logs"}},
		{"task retried", task(StateRetried, func(e *TaskEvent) { e.Attempt, e.Result, e.BackoffMS = 1, failed, ptr(int64(2000)) }), []string{"step", "task_id", "frames", "state", "attempt", "result", "backoff_ms"}},
		{"task succeeded", task(StateSucceeded, func(e *TaskEvent) { e.Attempt, e.Result = 2, resultOf("ok", ptr(0), ptr(0)) }), []string{"step", "task_id", "frames", "state", "attempt", "result"}},
		{"task failed", task(StateFailed, func(e *TaskEvent) { e.Attempt, e.Result = 3, failed }), []string{"step", "task_id", "frames", "state", "attempt", "result"}},
		{"task cancelled before it started", task(StateCancelled, func(e *TaskEvent) { e.Reason = "dependency-failed" }), []string{"step", "task_id", "frames", "state", "reason"}},
		{"task cancelled while it ran", task(StateCancelled, func(e *TaskEvent) {
			e.Attempt, e.Result, e.Reason = 1, resultOf("cancelled", nil, ptr(27)), "user-cancelled"
		}), []string{"step", "task_id", "frames", "state", "attempt", "result", "reason"}},
		{"task skipped", task(StateSkipped, func(e *TaskEvent) { e.Reason = "outputs-match" }), []string{"step", "task_id", "frames", "state", "reason"}},
		{"warning", &WarningEvent{Code: WarnVersionMismatch, Message: "installed openRender 1.1.0 differs from the bundle's 1.0.0", Details: map[string]string{"installed": "1.1.0", "manifest": "1.0.0"}}, []string{"code", "message", "details"}},
		{"warning with no details", &WarningEvent{Code: WarnOversubscribed, Message: "m"}, []string{"code", "message", "details"}},
	}
}

func TestEachEventIsOneCompactLineWithTheFieldsTheContractListsAndValidates(t *testing.T) {
	cases := allEvents()
	if len(cases) == 0 {
		t.Fatal("no event")
	}
	schema := publishedSchema(t)
	read := 0
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			em, buf := newJSON("run-1")
			em.Emit(tc.event)
			out := buf.String()
			if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
				t.Fatalf("the event is not exactly one line: %q", out)
			}
			line := strings.TrimSuffix(out, "\n")
			var compact bytes.Buffer
			if err := json.Compact(&compact, []byte(line)); err != nil || compact.String() != line {
				t.Errorf("the line is not compact JSON: %q", line)
			}
			got := decodeLines(t, out)[0]
			read++
			want := append(commonKeys(), tc.keys...)
			sort.Strings(want)
			if keys := sortedKeys(got); !slices.Equal(keys, want) {
				t.Errorf("fields %v, want %v\n%s", keys, want, line)
			}
			if got["schema"] != "orender-dispatch.progress" || got["version"] != "1.0.0" || got["run_id"] != "run-1" || got["kind"] != tc.event.Kind() {
				t.Errorf("the common fields are wrong: %s", line)
			}
			if err := schema.Validate([]byte(line)); err != nil {
				t.Errorf("the event does not validate: %v\n%s", err, line)
			}
		})
	}
	if read == 0 {
		t.Fatal("no line was read")
	}
}

func TestTheCommonFieldsAreSeqFromOneAndATimeInUTCWithMilliseconds(t *testing.T) {
	em, buf := newJSON("9f")
	for i := 0; i < 5; i++ {
		em.Emit(&StepEvent{Step: "Render", State: StateStarted})
	}
	events := decodeLines(t, buf.String())
	if len(events) != 5 {
		t.Fatalf("%d events, want 5", len(events))
	}
	for i, e := range events {
		if e["seq"] != float64(i+1) {
			t.Errorf("event %d has seq %v, want %d", i, e["seq"], i+1)
		}
		// 12:00:00.123456789 at UTC+2 is 10:00:00.123 in UTC: truncated to milliseconds.
		if e["time"] != "2026-12-17T10:00:00.123Z" {
			t.Errorf("time = %v", e["time"])
		}
	}
}

func TestTheDefaultClockIsTheSystemsAndStaysInUTC(t *testing.T) {
	var buf bytes.Buffer
	before := time.Now().UTC().Truncate(time.Millisecond)
	NewJSONLines(&buf, "r", nil).Emit(&StepEvent{Step: "s", State: StateStarted})
	after := time.Now().UTC().Add(time.Millisecond)
	stamp, ok := decodeLines(t, buf.String())[0]["time"].(string)
	if !ok {
		t.Fatal("no time")
	}
	got, err := time.Parse("2006-01-02T15:04:05.000Z", stamp)
	if err != nil || got.Before(before) || got.After(after) {
		t.Errorf("time %q (%v) is not between %v and %v", stamp, err, before, after)
	}
}

func TestEventJSONIsNotHTMLEscaped(t *testing.T) {
	em, buf := newJSON("r")
	em.Emit(&StepEvent{Step: "a<b>&c", State: StateFailed, Reason: "x < y && y > z"})
	em.Emit(&TaskEvent{Step: "a<b>&c", TaskID: "a<b>&c/frame=1", Frames: []int{1}, State: StateSkipped, Reason: "<outputs-match>"})
	em.Emit(&WarningEvent{Code: WarnVersionUnreadable, Message: "could not read the openRender version: <exit 3> & é", Details: map[string]string{"cause": "<exit 3> & é"}})
	out := buf.String()
	for _, escaped := range []string{`\u003c`, `\u003e`, `\u0026`} {
		if strings.Contains(out, escaped) {
			t.Errorf("the stream holds %s:\n%s", escaped, out)
		}
	}
	for _, want := range []string{`"step":"a<b>&c"`, `"reason":"x < y && y > z"`, `"cause":"<exit 3> & é"`} {
		if !strings.Contains(out, want) {
			t.Errorf("the stream lacks %s:\n%s", want, out)
		}
	}
	if err := publishedSchema(t).Validate([]byte(strings.Split(out, "\n")[0])); err != nil {
		t.Errorf("the event does not validate: %v", err)
	}
}

func TestAnEventThatLacksWhatItsStateRequiresFailsValidation(t *testing.T) {
	schema := publishedSchema(t)
	build := func(name string) string {
		for _, tc := range allEvents() {
			if tc.name == name {
				em, buf := newJSON("r")
				em.Emit(tc.event)
				return strings.TrimSuffix(buf.String(), "\n")
			}
		}
		t.Fatalf("no event named %q", name)
		return ""
	}
	without := func(line, key string) string {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		if _, ok := m[key]; !ok {
			t.Fatalf("the event has no %q to take away: %s", key, line)
		}
		delete(m, key)
		out, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	with := func(line, key string, value any) string {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		m[key] = value
		out, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	tests := []struct{ name, line string }{
		{"a failed task without its result", without(build("task failed"), "result")},
		{"a started task without its logs", without(build("task started"), "logs")},
		{"a started task without its attempt", without(build("task started"), "attempt")},
		{"a retried task without its back-off", without(build("task retried"), "backoff_ms")},
		{"a skipped task without its reason", without(build("task skipped"), "reason")},
		{"a run that ended without its counts", without(build("run succeeded"), "counts")},
		{"a run that started without resumed", without(build("run started"), "resumed")},
		{"a queued step without its count", without(build("step queued"), "tasks_total")},
		{"a warning without its details", without(build("warning"), "details")},
		{"a field its state does not carry: a queued task with an attempt", with(build("task queued"), "attempt", 1)},
		{"a field its state does not carry: a started step with a reason", with(build("step started"), "reason", "x")},
		{"a field no state carries", with(build("task queued"), "colour", "red")},
		{"a version that is not this schema's", with(build("task queued"), "version", "1.1.0")},
		{"a state that does not exist", with(build("task queued"), "state", "paused")},
		{"a seq of zero", with(build("task queued"), "seq", 0)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := schema.Validate([]byte(tc.line)); err == nil {
				t.Errorf("accepted:\n%s", tc.line)
			}
		})
	}
}

func TestTheReservedProgressStateValidatesWhenBuiltByHandAndNoEmitterWritesIt(t *testing.T) {
	// The reserved state is in the schema (FR-042, P-14); detection and forwarding are deferred to
	// v2-labs/orender-dispatch#7, so nothing here produces it.
	line := `{"schema":"orender-dispatch.progress","version":"1.0.0","seq":9,"time":"2026-12-17T10:00:01.000Z","run_id":"r","kind":"task","step":"Render","task_id":"Render/frame=1","frames":[1],"state":"progress","attempt":1,"fraction":0.5}`
	schema := publishedSchema(t)
	if err := schema.Validate([]byte(line)); err != nil {
		t.Errorf("a progress event built by hand does not validate: %v", err)
	}
	for _, fraction := range []string{"-0.01", "1.01"} {
		bad := strings.Replace(line, `"fraction":0.5`, `"fraction":`+fraction, 1)
		if err := schema.Validate([]byte(bad)); err == nil {
			t.Errorf("a fraction of %s was accepted", fraction)
		}
	}
	// Every state of every event the emitter is given in this spec, and none is "progress".
	em, buf := newJSON("r")
	for _, tc := range allEvents() {
		em.Emit(tc.event)
	}
	for _, e := range decodeLines(t, buf.String()) {
		if e["state"] == "progress" {
			t.Errorf("an emitted event is a progress event: %v", e)
		}
	}
}

func TestSeqFollowsTheLinesWhenSixteenGoroutinesEmit(t *testing.T) {
	em, buf := newJSON("r")
	schema := publishedSchema(t)
	const writers, each = 16, 25
	var wg sync.WaitGroup
	for g := 0; g < writers; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < each; n++ {
				em.Emit(&TaskEvent{Step: "Render", TaskID: fmt.Sprintf("Render/frame=%d", g*each+n), Frames: []int{g*each + n}, State: StateQueued})
			}
		}()
	}
	wg.Wait()
	lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
	if len(lines) != writers*each {
		t.Fatalf("%d lines, want %d", len(lines), writers*each)
	}
	for i, line := range lines {
		var e struct {
			Seq int `json:"seq"`
		}
		if err := json.Unmarshal([]byte(line), &e); err != nil || e.Seq != i+1 {
			t.Fatalf("line %d has seq %d (%v), want %d: %q", i, e.Seq, err, i+1, line)
		}
		if err := schema.Validate([]byte(line)); err != nil {
			t.Fatalf("line %d does not validate: %v", i, err)
		}
	}
}

func TestOnlyEventsAreOnTheStream(t *testing.T) {
	em, buf := newJSON("r")
	if buf.Len() != 0 {
		t.Fatalf("the emitter wrote %q before any event", buf.String())
	}
	for _, tc := range allEvents() {
		em.Emit(tc.event)
	}
	events := decodeLines(t, buf.String())
	if len(events) != len(allEvents()) {
		t.Errorf("%d lines for %d events", len(events), len(allEvents()))
	}
}
