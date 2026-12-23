package runner

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/progress"
)

// breakingEmitter is an emitter whose stream breaks when the event `at` returns true for is
// emitted: it keeps what it was given, and reports the error of the write that failed.
type breakingEmitter struct {
	recorder
	at   func(progress.Event) bool
	mu2  sync.Mutex
	err  error
	fail error
}

func (b *breakingEmitter) Emit(e progress.Event) {
	b.recorder.Emit(e)
	b.mu2.Lock()
	defer b.mu2.Unlock()
	if b.err == nil && b.at(e) {
		b.err = b.fail
	}
}

func (b *breakingEmitter) Err() error {
	b.mu2.Lock()
	defer b.mu2.Unlock()
	return b.err
}

func TestAFailedProgressWriteCancelsTheRunAsAnInterruptDoes(t *testing.T) {
	broken := errors.New("write |1: broken pipe")
	tests := []struct {
		name string
		at   func(progress.Event) bool
	}{
		{"as the first attempt starts", func(e progress.Event) bool {
			ev, ok := e.(*progress.TaskEvent)
			return ok && ev.State == progress.StateStarted
		}},
		{"on the very first event", func(progress.Event) bool { return true }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rig := newSchedRig(t, 1, func(StartSpec) behaviour { return behaviour{work: 20 * time.Millisecond} })
			em := &breakingEmitter{at: tc.at, fail: broken}
			var log strings.Builder
			cfg := rig.r.cfg
			cfg.Emitter, cfg.Log = em, &log
			sum := New(cfg).Run(t.Context(), testGraph(t, map[string]string{"Frames": "1-3"}))

			if sum.ExitCode != ExitCancelled {
				t.Fatalf("exit %d, want %d: %+v", sum.ExitCode, ExitCancelled, sum)
			}
			if !errors.Is(sum.ProgressError, broken) {
				t.Errorf("ProgressError = %v, want the write error", sum.ProgressError)
			}
			if sum.Counts.Succeeded != 0 || sum.Counts.Cancelled == 0 {
				t.Errorf("counts = %+v: nothing may have succeeded and what did not run is cancelled", sum.Counts)
			}
			if n := len(rig.f.started()); n > 1 {
				t.Errorf("%d launchers started, want at most the first", n)
			}
			// Every task is terminal, and the last event is the run's.
			events := em.all()
			if last, ok := events[len(events)-1].(*progress.RunEvent); !ok || last.State != progress.StateCancelled {
				t.Errorf("the last event is %+v, want the run cancelled", events[len(events)-1])
			}
			if !sum.ProgressCancelled {
				t.Error("ProgressCancelled is false for a run that was cancelled")
			}
			line := ProgressFailureLine(broken, true)
			if !strings.Contains(line, "broken pipe") || !strings.Contains(line, "progress") || strings.Contains(line, "\n") {
				t.Errorf("ProgressFailureLine = %q: one line that names the cause", line)
			}
			if strings.Count(log.String(), line+"\n") != 1 {
				t.Errorf("the run log holds the line %d times, want once:\n%s", strings.Count(log.String(), line+"\n"), log.String())
			}
		})
	}
}

// A write that fails after every task has ended has nothing left to cancel: the exit status is the
// tasks', the error is still reported, and the line does not say the run was cancelled.
func TestAFailedProgressWriteAfterTheLastTaskCancelsNothing(t *testing.T) {
	broken := errors.New("write |1: broken pipe")
	tests := []struct {
		name string
		at   func(progress.Event) bool
	}{
		{"on the end of the last task", func(e progress.Event) bool {
			ev, ok := e.(*progress.TaskEvent)
			return ok && ev.TaskID == "Render/frame=3" && ev.State == progress.StateSucceeded
		}},
		{"on the run's own end", func(e progress.Event) bool {
			ev, ok := e.(*progress.RunEvent)
			return ok && ev.State == progress.StateSucceeded
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rig := newSchedRig(t, 1, func(StartSpec) behaviour { return behaviour{work: 5 * time.Millisecond} })
			em := &breakingEmitter{at: tc.at, fail: broken}
			var log strings.Builder
			cfg := rig.r.cfg
			cfg.Emitter, cfg.Log = em, &log
			sum := New(cfg).Run(t.Context(), testGraph(t, map[string]string{"Frames": "1-3"}))
			if sum.ExitCode != 0 || sum.Counts.Succeeded != 5 {
				t.Fatalf("summary = %+v, want the tasks' own result", sum)
			}
			if !errors.Is(sum.ProgressError, broken) || sum.ProgressCancelled {
				t.Errorf("ProgressError = %v, ProgressCancelled = %v", sum.ProgressError, sum.ProgressCancelled)
			}
			line := ProgressFailureLine(broken, false)
			if strings.Contains(line, "cancel") || !strings.Contains(line, "the progress output failed (write |1: broken pipe)") || strings.Contains(line, "\n") {
				t.Errorf("ProgressFailureLine(err, false) = %q", line)
			}
			if !strings.HasSuffix(strings.TrimSuffix(log.String(), "\n"), line) || strings.Count(log.String(), "progress output failed") != 1 {
				t.Errorf("the run log does not end with the one line %q:\n%s", line, log.String())
			}
			if strings.Contains(log.String(), "the run is cancelled") {
				t.Errorf("the run log says the run is cancelled:\n%s", log.String())
			}
		})
	}
}

func TestAnEmitterWithNoErrorOrNoErrMethodChangesNothing(t *testing.T) {
	rig := newSchedRig(t, 2, func(StartSpec) behaviour { return behaviour{} })
	em := &breakingEmitter{at: func(progress.Event) bool { return false }}
	cfg := rig.r.cfg
	cfg.Emitter = em
	sum := New(cfg).Run(t.Context(), testGraph(t, map[string]string{"Frames": "1-3"}))
	if sum.ExitCode != 0 || sum.ProgressError != nil {
		t.Errorf("summary = %+v", sum)
	}
	// rig.r's recorder has no Err method: the same run, the same result.
	again := newSchedRig(t, 2, func(StartSpec) behaviour { return behaviour{} })
	if sum := again.r.Run(t.Context(), testGraph(t, map[string]string{"Frames": "1-3"})); sum.ExitCode != 0 || sum.ProgressError != nil {
		t.Errorf("summary with a plain emitter = %+v", sum)
	}
}
