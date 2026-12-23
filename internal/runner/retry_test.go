package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/progress"
)

// attemptsGraph is testGraph with a task that has attempts attempts.
func attemptsGraph(t *testing.T, overrides map[string]string, attempts int) *Graph {
	t.Helper()
	g, err := BuildGraph(GraphInput{Job: testJob(), Manifest: testManifest(), Params: newTestParams(t, nil, overrides, nil), MaxAttempts: attempts})
	if err != nil {
		t.Fatalf("BuildGraph: %v", err)
	}
	return g
}

// counter counts the starts of each key, for a launcher that fails its first attempts.
type counter struct {
	mu sync.Mutex
	n  map[string]int
}

func (c *counter) next(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n == nil {
		c.n = map[string]int{}
	}
	c.n[key]++
	return c.n[key]
}

// states are the states of a task's events, in order.
func states(events []*progress.TaskEvent) []string {
	var out []string
	for _, e := range events {
		out = append(out, e.State)
	}
	return out
}

// count is how many of states are state.
func count(states []string, state string) int {
	n := 0
	for _, s := range states {
		if s == state {
			n++
		}
	}
	return n
}

// waitSummary is the summary Run sends, within five seconds.
func waitSummary(t *testing.T, done <-chan Summary) Summary {
	t.Helper()
	select {
	case sum := <-done:
		return sum
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not end")
		return Summary{}
	}
}

// until polls cond for up to five seconds.
func until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestBackoffDoublesFromTwoSecondsAndStopsAtSixty(t *testing.T) {
	tests := []struct {
		attempt int
		want    time.Duration
	}{
		{1, 2 * time.Second}, {2, 4 * time.Second}, {3, 8 * time.Second}, {4, 16 * time.Second}, {5, 32 * time.Second},
		{6, 60 * time.Second}, {7, 60 * time.Second}, {40, 60 * time.Second}, {1000, 60 * time.Second},
	}
	if len(tests) == 0 {
		t.Fatal("no cases")
	}
	for _, tc := range tests {
		if got := Backoff(tc.attempt); got != tc.want {
			t.Errorf("Backoff(%d) = %v, want %v", tc.attempt, got, tc.want)
		}
	}
}

func TestRetriesAreAtLeastZeroAndReachTheOptions(t *testing.T) {
	if _, err := ResolveOptions(OptionsInput{Cores: 4, Retries: -1}); !errors.Is(err, ErrUsage) {
		t.Errorf("Retries -1: %v, want a usage error", err)
	}
	for _, retries := range []int{0, 2, 7} {
		got, err := ResolveOptions(OptionsInput{Cores: 4, Retries: retries})
		if err != nil || got.Retries != retries {
			t.Errorf("Retries %d: %+v, %v", retries, got, err)
		}
	}
}

func TestATaskThatFailsOnceSucceedsOnAttemptTwoWithABackoff(t *testing.T) {
	var starts counter
	rig := newSchedRig(t, 2, func(spec StartSpec) behaviour {
		if frameOf(spec) == "2" && starts.next("2") == 1 {
			return behaviour{exit: 22}
		}
		return behaviour{}
	})
	sum := rig.r.Run(t.Context(), attemptsGraph(t, map[string]string{"Frames": "1-3"}, 3))
	if sum.ExitCode != 0 || sum.Counts != (progress.Counts{Succeeded: 5}) {
		t.Fatalf("summary = %+v", sum)
	}
	events := rig.rec.taskEvents("Render/frame=2")
	want := []string{progress.StateQueued, progress.StateStarted, progress.StateRetried, progress.StateStarted, progress.StateSucceeded}
	if !slices.Equal(states(events), want) {
		t.Fatalf("states %q, want %q", states(events), want)
	}
	first, retried, second, done := events[1], events[2], events[3], events[4]
	if first.Attempt != 1 || first.MaxAttempts != 3 || first.Logs == nil || first.Logs.Stdout != "logs/Render/frame=2/attempt-1.stdout.log" {
		t.Errorf("first start = %+v", first)
	}
	if retried.Attempt != 1 || retried.BackoffMS == nil || *retried.BackoffMS != 2000 ||
		retried.Result == nil || retried.Result.Reason != "exit_255" || retried.Logs != nil || retried.MaxAttempts != 0 || retried.Reason != "" {
		t.Errorf("retried event = %+v, result %+v", retried, retried.Result)
	}
	if second.Attempt != 2 || second.MaxAttempts != 3 || second.Logs == nil || second.Logs.Stderr != "logs/Render/frame=2/attempt-2.stderr.log" {
		t.Errorf("second start = %+v", second)
	}
	if done.Attempt != 2 || done.Result == nil || done.Result.Reason != "ok" {
		t.Errorf("succeeded event = %+v, result %+v", done, done.Result)
	}
	if got := rig.r.cfg.Clock.(*stepClock).waits(); !slices.Equal(got, []time.Duration{2 * time.Second}) {
		t.Errorf("the run waited %v, want one back-off of 2s", got)
	}
	for _, n := range []string{"1", "2"} {
		for _, stream := range []string{"stdout", "stderr"} {
			if _, err := os.Stat(filepath.Join(rig.root, "run", "logs", "Render", "frame=2", "attempt-"+n+"."+stream+".log")); err != nil {
				t.Errorf("attempt %s %s log: %v", n, stream, err)
			}
		}
	}
	line := progress.Line(retried)
	if !strings.Contains(line, "will retry") || !strings.Contains(line, "in 2s") {
		t.Errorf("the retried line is %q", line)
	}
}

func TestATaskThatFailsEveryAttemptFailsAfterRetriesPlusOneAndItsDependantsAreCancelled(t *testing.T) {
	rig := newSchedRig(t, 2, func(spec StartSpec) behaviour {
		if slices.Contains(spec.Argv, "shaders") {
			return behaviour{exit: 21}
		}
		return behaviour{}
	})
	sum := rig.r.Run(t.Context(), attemptsGraph(t, map[string]string{"Frames": "1-2"}, 3))
	if sum.ExitCode != ExitTaskFailed || sum.Counts != (progress.Counts{Succeeded: 1, Failed: 1, Cancelled: 2}) {
		t.Fatalf("summary = %+v", sum)
	}
	events := rig.rec.taskEvents("CompileShaders")
	want := []string{
		progress.StateQueued, progress.StateStarted, progress.StateRetried, progress.StateStarted, progress.StateRetried,
		progress.StateStarted, progress.StateFailed,
	}
	if !slices.Equal(states(events), want) {
		t.Fatalf("states %q, want %q", states(events), want)
	}
	if b := events[2].BackoffMS; b == nil || *b != 2000 {
		t.Errorf("first back-off %v", b)
	}
	if b := events[4].BackoffMS; b == nil || *b != 4000 {
		t.Errorf("second back-off %v", b)
	}
	last := events[6]
	if last.Attempt != 3 || last.Result == nil || last.Result.Reason != "exit_1" || last.BackoffMS != nil {
		t.Errorf("failed event = %+v, result %+v", last, last.Result)
	}
	for _, id := range []string{"Render/frame=1", "Render/frame=2"} {
		got := rig.rec.taskEvents(id)
		if final := got[len(got)-1]; final.State != progress.StateCancelled || final.Reason != "dependency-failed" || final.Attempt != 0 {
			t.Errorf("%s ended as %+v", id, final)
		}
	}
	if got := len(rig.f.started()); got != 3+1 {
		t.Errorf("%d launchers started, want 3 attempts of the shaders and the textures once", got)
	}
}

func TestAFailingFrameDoesNotStopTheIndependentFramesWhileItRetries(t *testing.T) {
	rig := newSchedRig(t, 2, func(spec StartSpec) behaviour {
		if frameOf(spec) == "2" {
			return behaviour{exit: 22}
		}
		return behaviour{}
	})
	sum := rig.r.Run(t.Context(), attemptsGraph(t, map[string]string{"Frames": "1-3"}, 3))
	if sum.ExitCode != ExitTaskFailed || sum.Counts != (progress.Counts{Succeeded: 4, Failed: 1}) {
		t.Fatalf("summary = %+v", sum)
	}
	if got := rig.r.cfg.Clock.(*stepClock).waits(); !slices.Equal(got, []time.Duration{2 * time.Second, 4 * time.Second}) {
		t.Errorf("the run waited %v, want 2s then 4s", got)
	}
	for _, id := range []string{"Render/frame=1", "Render/frame=3"} {
		if got := states(rig.rec.taskEvents(id)); got[len(got)-1] != progress.StateSucceeded {
			t.Errorf("%s: %q", id, got)
		}
	}
}

func TestAFullDiskIsRetriedAndItsMessageIsKeptInTheFirstAttemptsLog(t *testing.T) {
	// A stub that cannot write its output exits 255 after saying so on its stderr. It is scripted,
	// never a chmod, which root would ignore (spec edge case).
	var starts counter
	rig := newSchedRig(t, 1, func(spec StartSpec) behaviour {
		if frameOf(spec) == "2" && starts.next("2") == 1 {
			return behaviour{exit: 22, stderr: "cannot write output\n"}
		}
		return behaviour{stderr: "rendered\n"}
	})
	sum := rig.r.Run(t.Context(), attemptsGraph(t, map[string]string{"Frames": "2"}, 3))
	if sum.ExitCode != 0 {
		t.Fatalf("summary = %+v", sum)
	}
	events := rig.rec.taskEvents("Render/frame=2")
	retried := events[2]
	if retried.State != progress.StateRetried || retried.Result == nil || retried.Result.Reason != "exit_255" {
		t.Fatalf("the failed attempt: %+v", retried)
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(rig.root, "run", "logs", "Render", "frame=2", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if got := read("attempt-1.stderr.log"); got != "cannot write output\n" {
		t.Errorf("the first attempt's stderr = %q: the underlying reason was lost", got)
	}
	if got := read("attempt-2.stderr.log"); got != "rendered\n" {
		t.Errorf("the second attempt's stderr = %q", got)
	}
}

func TestACancelledAttemptIsNeverRetried(t *testing.T) {
	rig := newSchedRig(t, 1, func(StartSpec) behaviour { return behaviour{hang: true} })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan Summary, 1)
	go func() { done <- rig.r.Run(ctx, attemptsGraph(t, map[string]string{"Frames": "1"}, 3)) }()
	until(t, "the first launcher", func() bool { return len(rig.f.started()) == 1 })
	cancel()
	sum := waitSummary(t, done)
	if sum.ExitCode != ExitCancelled {
		t.Fatalf("summary = %+v", sum)
	}
	events := rig.rec.taskEvents("CompileShaders")
	last := events[len(events)-1]
	if slices.Contains(states(events), progress.StateRetried) || last.State != progress.StateCancelled || last.Reason != "user-cancelled" || last.Attempt != 1 {
		t.Errorf("events %q, last %+v", states(events), last)
	}
	if got := rig.r.cfg.Clock.(*stepClock).waits(); len(got) != 0 {
		t.Errorf("a cancelled attempt waited %v for a retry", got)
	}
}

// gateClock holds every back-off until the test lets one end.
type gateClock struct {
	*stepClock
	gate chan time.Time
}

func (c gateClock) After(d time.Duration) <-chan time.Time {
	c.stepClock.After(d)
	return c.gate
}

func TestATaskCancelledInItsBackoffKeepsItsLastAttemptAndResult(t *testing.T) {
	var starts counter
	rig := newSchedRig(t, 1, func(spec StartSpec) behaviour {
		if slices.Contains(spec.Argv, "shaders") && starts.next("shaders") == 1 {
			return behaviour{exit: 22}
		}
		return behaviour{}
	})
	cfg := rig.r.cfg
	cfg.Clock = gateClock{stepClock: cfg.Clock.(*stepClock), gate: make(chan time.Time, 1)}
	r := New(cfg)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan Summary, 1)
	go func() { done <- r.Run(ctx, attemptsGraph(t, map[string]string{"Frames": "1"}, 3)) }()
	until(t, "the retried event", func() bool {
		return slices.Contains(states(rig.rec.taskEvents("CompileShaders")), progress.StateRetried)
	})
	cancel()
	var sum Summary
	select {
	case sum = <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not end after the cancel in the back-off")
	}
	if sum.ExitCode != ExitCancelled {
		t.Fatalf("summary = %+v", sum)
	}
	events := rig.rec.taskEvents("CompileShaders")
	last := events[len(events)-1]
	if last.State != progress.StateCancelled || last.Reason != "user-cancelled" || last.Attempt != 1 || last.Result == nil || last.Result.Reason != "exit_255" {
		t.Errorf("last event = %+v, result %+v", last, last.Result)
	}
	shaders := 0
	for _, spec := range rig.f.started() {
		if slices.Contains(spec.Argv, "shaders") {
			shaders++
		}
	}
	if shaders != 1 {
		t.Errorf("%d launchers started for the shaders, want only the first attempt", shaders)
	}
	got := rig.rec.taskEvents("Render/frame=1")
	if final := got[len(got)-1]; final.State != progress.StateCancelled || final.Reason != "run-cancelled" {
		t.Errorf("Render/frame=1 ended as %+v", final)
	}
}

func TestATaskInItsBackoffDoesNotHoldAProcessSlot(t *testing.T) {
	var starts counter
	rig := newSchedRig(t, 1, func(spec StartSpec) behaviour {
		if frameOf(spec) == "1" && starts.next("1") == 1 {
			return behaviour{exit: 22}
		}
		return behaviour{}
	})
	gate := make(chan time.Time, 1)
	cfg := rig.r.cfg
	cfg.Clock = gateClock{stepClock: cfg.Clock.(*stepClock), gate: gate}
	r := New(cfg)
	done := make(chan Summary, 1)
	go func() { done <- r.Run(t.Context(), attemptsGraph(t, map[string]string{"Frames": "1-2"}, 3)) }()
	// With one process, frame 2 can only run while frame 1 waits for its second attempt.
	until(t, "frame 2 to succeed during the back-off of frame 1", func() bool {
		return slices.Contains(states(rig.rec.taskEvents("Render/frame=2")), progress.StateSucceeded)
	})
	if got := states(rig.rec.taskEvents("Render/frame=1")); count(got, progress.StateStarted) != 1 {
		t.Errorf("frame 1 started again before its back-off ended: %q", got)
	}
	gate <- time.Time{}
	sum := waitSummary(t, done)
	if sum.ExitCode != 0 || sum.Counts != (progress.Counts{Succeeded: 4}) {
		t.Fatalf("summary = %+v", sum)
	}
	if got := states(rig.rec.taskEvents("Render/frame=1")); got[len(got)-1] != progress.StateSucceeded || count(got, progress.StateStarted) != 2 {
		t.Errorf("frame 1: %q", got)
	}
}

func TestAPermanentFailureIsNeverRetriedAndAnotherOneIs(t *testing.T) {
	tests := []struct {
		name      string
		behaviour behaviour
		reason    string
		attempts  int // the attempts of frame 2 with --retries 2
	}{
		{"openrender not found", behaviour{exit: 20}, "openrender_not_found", 1},
		{"a launcher configuration error", behaviour{exit: 3}, "config", 1},
		{"a launcher usage error", behaviour{exit: 2}, "config", 1},
		{"the launcher missing", behaviour{notFound: true}, "launcher_not_found", 1},
		{"a control: exit 255 is retried", behaviour{exit: 22}, "exit_255", 3},
		{"a control: a signal is retried", behaviour{signal: "SIGKILL"}, "signal", 3},
		{"a control: a start error is retried", behaviour{startErr: errors.New("fork failed")}, "start_error", 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rig := newSchedRig(t, 2, func(spec StartSpec) behaviour {
				if frameOf(spec) == "2" {
					return tc.behaviour
				}
				return behaviour{}
			})
			sum := rig.r.Run(t.Context(), attemptsGraph(t, map[string]string{"Frames": "1-3"}, 3))
			if sum.ExitCode != ExitTaskFailed || sum.Counts != (progress.Counts{Succeeded: 4, Failed: 1}) {
				t.Fatalf("summary = %+v", sum)
			}
			events := rig.rec.taskEvents("Render/frame=2")
			if got := count(states(events), progress.StateStarted); got != tc.attempts {
				t.Errorf("%d attempts, want %d (%q)", got, tc.attempts, states(events))
			}
			if got := count(states(events), progress.StateRetried); got != tc.attempts-1 {
				t.Errorf("%d retried events, want %d (%q)", got, tc.attempts-1, states(events))
			}
			final := events[len(events)-1]
			if final.State != progress.StateFailed || final.Attempt != tc.attempts || final.Result == nil || final.Result.Reason != tc.reason {
				t.Errorf("final event = %+v, result %+v, want failed on attempt %d for %s", final, final.Result, tc.attempts, tc.reason)
			}
			if got := len(rig.r.cfg.Clock.(*stepClock).waits()); got != tc.attempts-1 {
				t.Errorf("the run waited %d times, want %d: a permanent failure has no back-off", got, tc.attempts-1)
			}
		})
	}
}

func TestAPermanentFailureStillCancelsItsDependants(t *testing.T) {
	rig := newSchedRig(t, 2, func(spec StartSpec) behaviour {
		if slices.Contains(spec.Argv, "shaders") {
			return behaviour{exit: 20}
		}
		return behaviour{}
	})
	sum := rig.r.Run(t.Context(), attemptsGraph(t, map[string]string{"Frames": "1-2"}, 3))
	if sum.ExitCode != ExitTaskFailed || sum.Counts != (progress.Counts{Succeeded: 1, Failed: 1, Cancelled: 2}) {
		t.Fatalf("summary = %+v", sum)
	}
	if got := rig.r.cfg.Clock.(*stepClock).waits(); len(got) != 0 {
		t.Errorf("waited %v", got)
	}
}
