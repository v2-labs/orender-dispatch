package runner

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/progress"
)

// recorder is an Emitter that keeps the events it is given.
type recorder struct {
	mu     sync.Mutex
	events []progress.Event
}

func (r *recorder) Emit(e progress.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *recorder) all() []progress.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.events)
}

// taskEvents are the task events of one task, in order.
func (r *recorder) taskEvents(id string) []*progress.TaskEvent {
	var out []*progress.TaskEvent
	for _, e := range r.all() {
		if t, ok := e.(*progress.TaskEvent); ok && t.TaskID == id {
			out = append(out, t)
		}
	}
	return out
}

type schedRig struct {
	r    *Runner
	f    *fakeStarter
	rec  *recorder
	root string
}

func newSchedRig(t *testing.T, processes int, of func(StartSpec) behaviour) *schedRig {
	t.Helper()
	rig := newAttemptRig(t, of)
	rec := &recorder{}
	cfg := rig.r.cfg
	cfg.Emitter = rec
	cfg.Bundle = "/b"
	cfg.Options = Options{Processes: processes, Threads: 2}
	return &schedRig{r: New(cfg), f: rig.f, rec: rec, root: rig.root}
}

func frameOf(spec StartSpec) string {
	i := slices.Index(spec.Argv, "--frame")
	if i < 0 {
		return ""
	}
	return spec.Argv[i+1]
}

func TestNoMoreThanPAttemptsRunAtOnceUnderRace(t *testing.T) {
	const p = 3
	rig := newSchedRig(t, p, func(StartSpec) behaviour { return behaviour{work: 2 * time.Millisecond} })
	g := testGraph(t, map[string]string{"Frames": "1-200"})
	sum := rig.r.Run(t.Context(), g)
	if sum.ExitCode != 0 || sum.Counts.Succeeded != 202 {
		t.Fatalf("summary = %+v", sum)
	}
	if peak := rig.f.peak(); peak > p || peak < 2 {
		t.Errorf("peak concurrency = %d, want between 2 and %d", peak, p)
	}
	if got := len(rig.f.started()); got != 202 {
		t.Errorf("%d launchers started, want 202", got)
	}
}

func TestAFailingTaskDoesNotStopTheIndependentOnes(t *testing.T) {
	rig := newSchedRig(t, 2, func(spec StartSpec) behaviour {
		if frameOf(spec) == "2" {
			return behaviour{exit: 22}
		}
		return behaviour{}
	})
	g := testGraph(t, map[string]string{"Frames": "1-4"})
	sum := rig.r.Run(t.Context(), g)
	if sum.ExitCode != ExitTaskFailed || sum.Counts != (progress.Counts{Succeeded: 5, Failed: 1}) {
		t.Fatalf("summary = %+v", sum)
	}
	events := rig.rec.taskEvents("Render/frame=2")
	last := events[len(events)-1]
	if last.State != progress.StateFailed || last.Result == nil || last.Result.Reason != "exit_255" {
		t.Errorf("last event of the failing task = %+v", last)
	}
}

func TestAFailedPreStepCancelsTheFramesAndTheRunFails(t *testing.T) {
	rig := newSchedRig(t, 2, func(spec StartSpec) behaviour {
		if slices.Contains(spec.Argv, "shaders") {
			return behaviour{exit: 21}
		}
		return behaviour{}
	})
	g := testGraph(t, map[string]string{"Frames": "1-3"})
	sum := rig.r.Run(t.Context(), g)
	if sum.ExitCode != ExitTaskFailed || sum.Counts != (progress.Counts{Succeeded: 1, Failed: 1, Cancelled: 3}) {
		t.Fatalf("summary = %+v", sum)
	}
	for _, e := range rig.rec.taskEvents("Render/frame=1") {
		if e.State == progress.StateCancelled && (e.Reason != "dependency-failed" || e.Attempt != 0 || e.Result != nil) {
			t.Errorf("cancelled before it started: %+v", e)
		}
	}
	if got := rig.f.started(); len(got) != 2 {
		t.Errorf("%d launchers started, want only the two pre-steps", len(got))
	}
}

func TestRunOwnsEveryGoroutineItStarts(t *testing.T) {
	before := runtime.NumGoroutine()
	rig := newSchedRig(t, 4, func(StartSpec) behaviour { return behaviour{work: time.Millisecond} })
	rig.r.Run(t.Context(), testGraph(t, map[string]string{"Frames": "1-40"}))
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Errorf("goroutines: %d before Run, %d after", before, after)
	}
}

func TestRunEmitsTheEventsOfContractsInOrder(t *testing.T) {
	rig := newSchedRig(t, 1, func(spec StartSpec) behaviour {
		if frameOf(spec) == "2" {
			return behaviour{exit: 21, stderr: "boom\n"}
		}
		return behaviour{}
	})
	rig.r.Run(t.Context(), testGraph(t, map[string]string{"Frames": "1-2"}))
	events := rig.rec.all()
	if len(events) == 0 {
		t.Fatal("Run emitted no event")
	}

	run, ok := events[0].(*progress.RunEvent)
	if !ok || run.State != progress.StateStarted || run.Bundle != "/b" || run.Resumed || run.Processes != 1 || run.Threads != 2 || run.TasksTotal != 4 {
		t.Fatalf("first event = %+v", events[0])
	}
	var lines []string
	for _, e := range events {
		lines = append(lines, progress.Line(e))
	}
	wantPrefix := []string{
		"run started: /b, 4 tasks, 1 process x 2 threads",
		"step CompileShaders queued (1 task)",
		"step BakeTextures queued (1 task)",
		"step Render queued (2 tasks)",
		"task CompileShaders queued",
		"task BakeTextures queued",
		"task Render/frame=1 queued",
		"task Render/frame=2 queued",
	}
	if !slices.Equal(lines[:len(wantPrefix)], wantPrefix) {
		t.Errorf("opening events:\n%s\nwant:\n%s", strings.Join(lines[:len(wantPrefix)], "\n"), strings.Join(wantPrefix, "\n"))
	}

	closing, ok := events[len(events)-1].(*progress.RunEvent)
	if !ok || closing.State != progress.StateFailed || closing.ExitCode == nil || *closing.ExitCode != 4 ||
		closing.DurationMS == nil || closing.Counts == nil || *closing.Counts != (progress.Counts{Succeeded: 3, Failed: 1}) {
		t.Fatalf("closing event = %+v", events[len(events)-1])
	}

	for _, id := range []string{"CompileShaders", "BakeTextures", "Render/frame=1", "Render/frame=2"} {
		var states []string
		for _, e := range rig.rec.taskEvents(id) {
			states = append(states, e.State)
		}
		terminal := progress.StateSucceeded
		if id == "Render/frame=2" {
			terminal = progress.StateFailed
		}
		if want := []string{progress.StateQueued, progress.StateStarted, terminal}; !slices.Equal(states, want) {
			t.Errorf("%s: states %q, want %q", id, states, want)
		}
	}

	started := rig.rec.taskEvents("Render/frame=1")[1]
	if started.Attempt != 1 || started.MaxAttempts != 1 || !slices.Equal(started.Frames, []int{1}) ||
		started.Logs == nil || started.Logs.Stdout != "logs/Render/frame=1/attempt-1.stdout.log" || started.Logs.Stderr != "logs/Render/frame=1/attempt-1.stderr.log" {
		t.Errorf("started event = %+v", started)
	}
	pre := rig.rec.taskEvents("CompileShaders")[1]
	if pre.Logs == nil || pre.Logs.Stdout != "logs/CompileShaders/task/attempt-1.stdout.log" || pre.Frames == nil || len(pre.Frames) != 0 {
		t.Errorf("pre-step started event = %+v", pre)
	}
	failed := rig.rec.taskEvents("Render/frame=2")[2]
	if failed.Attempt != 1 || failed.Result == nil || failed.Result.Reason != "exit_1" ||
		failed.Result.ExitCode == nil || *failed.Result.ExitCode != 1 ||
		failed.Result.LauncherExitCode == nil || *failed.Result.LauncherExitCode != 21 || failed.Result.Files == nil {
		t.Errorf("failed event = %+v result %+v", failed, failed.Result)
	}
	ok1 := rig.rec.taskEvents("Render/frame=1")[2]
	if ok1.Result == nil || ok1.Result.Reason != "ok" || ok1.Result.DurationMS <= 0 {
		t.Errorf("succeeded event result = %+v", ok1.Result)
	}

	var steps []string
	for _, e := range events {
		if s, ok := e.(*progress.StepEvent); ok && s.State != progress.StateQueued {
			steps = append(steps, progress.Line(s))
		}
	}
	want := []string{
		"step CompileShaders started", "step BakeTextures started",
		"step CompileShaders succeeded", "step BakeTextures succeeded",
		"step Render started", "step Render failed: task Render/frame=2 failed: exit_1",
	}
	slices.Sort(steps)
	slices.Sort(want)
	if !slices.Equal(steps, want) {
		t.Errorf("step events %q, want %q", steps, want)
	}
}

func TestEveryEventAlsoReachesTheRunLog(t *testing.T) {
	rig := newSchedRig(t, 1, nil)
	var log strings.Builder
	cfg := rig.r.cfg
	cfg.Log = &log
	cfg.Emitter = nil
	New(cfg).Run(t.Context(), testGraph(t, map[string]string{"Frames": "1"}))
	if !strings.HasPrefix(log.String(), "run started: /b, 3 tasks") || !strings.Contains(log.String(), "run succeeded: 3 succeeded, 0 failed, 0 cancelled, 0 skipped") {
		t.Errorf("run log:\n%s", log.String())
	}
	if lines := strings.Count(log.String(), "\n"); lines != 20 {
		t.Errorf("%d lines in the run log, want 20 (1 run start, 3 step and 3 task queued, 3 each of task started, step started, task succeeded, step succeeded, 1 run end)", lines)
	}
}

func TestACompleteRunExitsZero(t *testing.T) {
	rig := newSchedRig(t, 2, nil)
	sum := rig.r.Run(t.Context(), testGraph(t, nil))
	if sum.ExitCode != 0 || sum.Counts != (progress.Counts{Succeeded: 7}) || sum.Duration <= 0 {
		t.Errorf("summary = %+v", sum)
	}
	all := rig.rec.all()
	if len(all) == 0 {
		t.Fatal("Run emitted no event")
	}
	closing, _ := all[len(all)-1].(*progress.RunEvent)
	if closing == nil || closing.State != progress.StateSucceeded || closing.ExitCode == nil || *closing.ExitCode != 0 {
		t.Errorf("closing event = %+v", closing)
	}
}

func TestALauncherThatExits27WithNoCancellationFailsTheRun(t *testing.T) {
	// 27 is the launcher's "cancelled": it exits so on any SIGTERM. Without a cancel of the run or
	// a timeout nothing sent one, so the task failed, and the user did not cancel anything.
	rig := newSchedRig(t, 1, func(spec StartSpec) behaviour {
		if frameOf(spec) == "2" {
			return behaviour{exit: 27}
		}
		return behaviour{}
	})
	sum := rig.r.Run(t.Context(), testGraph(t, map[string]string{"Frames": "1-2"}))
	if sum.ExitCode != ExitTaskFailed || sum.Counts != (progress.Counts{Succeeded: 3, Failed: 1}) {
		t.Fatalf("summary = %+v, want exit 4 with one failed task", sum)
	}
	last := rig.rec.taskEvents("Render/frame=2")
	got := last[len(last)-1]
	if got.State != progress.StateFailed || got.Reason != "" || got.Result == nil || got.Result.Reason != "cancelled" {
		t.Errorf("last event = %+v, result %+v: want failed, no user-cancelled reason, result reason cancelled", got, got.Result)
	}
}

func TestCancellingTheContextEndsRunAndEveryGoroutine(t *testing.T) {
	before := runtime.NumGoroutine()
	rig := newSchedRig(t, 3, func(StartSpec) behaviour { return behaviour{hang: true} })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan Summary)
	go func() { done <- rig.r.Run(ctx, testGraph(t, map[string]string{"Frames": "1-9"})) }()
	for deadline := time.Now().Add(5 * time.Second); len(rig.f.started()) < 2 && time.Now().Before(deadline); {
		time.Sleep(2 * time.Millisecond)
	}
	cancel()
	var sum Summary
	select {
	case sum = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return after its context was cancelled")
	}
	if sum.ExitCode != ExitCancelled {
		t.Errorf("exit %d, want %d: %+v", sum.ExitCode, ExitCancelled, sum)
	}
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Errorf("goroutines: %d before Run, %d after the cancel", before, after)
	}
}
