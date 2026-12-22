package runner

import (
	"context"
	"fmt"
	"io"
	"path"
	"sync"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/progress"
)

// The exit statuses of a run that has run (contracts/cli.md).
const (
	ExitOK         = 0
	ExitTaskFailed = 4
	ExitCancelled  = 5
)

// Config is what a Runner needs.
type Config struct {
	// Bundle is the bundle as the user gave it, for the run event.
	Bundle string
	// BundleRoot and RunDir are absolute.
	BundleRoot string
	RunDir     string
	// Executable replaces the command orender-dispatch of a task (P-21).
	Executable string
	// Environ is the environment of every launcher the runner starts.
	Environ []string
	Starter ProcessStarter
	Clock   Clock
	Emitter Emitter
	// Log receives the human line of every event (the run log, T118).
	Log     io.Writer
	Options Options
	// Installed and BundleVersion are the openRender versions found and the manifest's; when
	// both are known and differ the run warns once (FR-028). An empty one is unknown.
	Installed, BundleVersion string
	// VersionError is why Installed is unknown, when asking the install for it failed.
	VersionError string
}

// Summary is how a run ended.
type Summary struct {
	ExitCode int
	Counts   progress.Counts
	Duration time.Duration
}

// Runner runs a graph of tasks.
type Runner struct{ cfg Config }

// New returns a Runner. A nil Clock is the system clock.
func New(cfg Config) *Runner {
	if cfg.Clock == nil {
		cfg.Clock = systemClock{}
	}
	return &Runner{cfg: cfg}
}

// Run runs the graph's tasks, at most Options.Processes at a time, and returns when every task
// is terminal and every goroutine it started has ended. It emits every event, from this
// goroutine alone, so the order is deterministic. Cancelling ctx cancels the run: the attempts
// that run are ended (cancel.go) and the tasks that have not started are cancelled.
func (r *Runner) Run(ctx context.Context, g *Graph) Summary {
	began := r.cfg.Clock.Now()
	steps := g.Steps()
	tasks := g.Tasks()
	r.emit(&progress.RunEvent{
		State: progress.StateStarted, Bundle: r.cfg.Bundle, Processes: r.cfg.Options.Processes,
		Threads: r.cfg.Options.Threads, TasksTotal: len(tasks),
	})
	r.warnings()
	for _, s := range steps {
		r.emit(&progress.StepEvent{Step: s.Name, State: progress.StateQueued, TasksTotal: s.Tasks})
	}
	byID := make(map[string]Task, len(tasks))
	for _, t := range tasks {
		byID[t.ID] = t
		r.emit(&progress.TaskEvent{Step: t.Step, TaskID: t.ID, Frames: t.Frames, State: progress.StateQueued})
	}

	type finished struct {
		id  string
		res Result
	}
	results := make(chan finished)
	var wg sync.WaitGroup
	running, cancelled, interrupted := 0, false, false
	// cancel ends the run: nothing more starts and what has not started is cancelled.
	cancel := func() {
		cancelled = true
		r.emitChanges(g, g.CancelQueued(ReasonRunCancelled), byID)
	}
	for !g.Done() {
		for !cancelled && running < max(1, r.cfg.Options.Processes) {
			ready := g.Ready()
			if len(ready) == 0 {
				break
			}
			task := byID[ready[0]]
			r.emitStepStates(g.Begin(task.ID))
			r.emit(r.startedEvent(task))
			running++
			wg.Add(1)
			go func() {
				defer wg.Done()
				results <- finished{task.ID, r.attempt(ctx, task, 1, r.graceOf(task))}
			}()
		}
		if running == 0 {
			if !cancelled && ctx.Err() != nil {
				cancel()
				continue
			}
			break // nothing can run and nothing runs: the rest is unreachable
		}
		var done <-chan struct{}
		if !cancelled {
			done = ctx.Done()
		}
		select {
		case f := <-results:
			running--
			if r.finish(g, byID[f.id], f.res, byID) {
				interrupted = true
			}
		case <-done:
			cancel()
		}
	}
	wg.Wait()

	// 0 only when every task succeeded or was skipped; otherwise 5 for a run the user cancelled
	// and 4 for the rest. The counts decide, so a task that ended any other way never gives 0.
	counts := g.Counts()
	exit, state := ExitOK, progress.StateSucceeded
	if counts.Succeeded+counts.Skipped != len(tasks) {
		if cancelled || interrupted {
			exit, state = ExitCancelled, progress.StateCancelled
		} else {
			exit, state = ExitTaskFailed, progress.StateFailed
		}
	}
	duration := r.cfg.Clock.Now().Sub(began)
	ms := duration.Milliseconds()
	r.emit(&progress.RunEvent{State: state, Counts: &counts, DurationMS: &ms, ExitCode: &exit})
	return Summary{ExitCode: exit, Counts: counts, Duration: duration}
}

// graceOf is the grace period of a task: --grace, else the step's own.
func (r *Runner) graceOf(task Task) time.Duration {
	if r.cfg.Options.Grace > 0 {
		return r.cfg.Options.Grace
	}
	return task.Grace
}

func (r *Runner) startedEvent(task Task) *progress.TaskEvent {
	name := "task"
	if len(task.Frames) == 1 {
		name = fmt.Sprintf("frame=%d", task.Frames[0])
	}
	prefix := path.Join("logs", task.Step, name)
	return &progress.TaskEvent{
		Step: task.Step, TaskID: task.ID, Frames: task.Frames, State: progress.StateStarted, Attempt: 1, MaxAttempts: task.MaxAttempts,
		Logs: &progress.Logs{Stdout: prefix + "/attempt-1.stdout.log", Stderr: prefix + "/attempt-1.stderr.log"},
	}
}

// finish records the end of a task's only attempt and emits what it caused. It reports whether
// the attempt was ended because the run was cancelled.
func (r *Runner) finish(g *Graph, task Task, res Result, byID map[string]Task) (interrupted bool) {
	state, reason, stepReason := progress.StateSucceeded, "", ""
	switch {
	case res.Reason == ResultOK:
	case res.Interrupted:
		state, reason, stepReason = progress.StateCancelled, ReasonUserCancelled, ReasonUserCancelled
	default:
		state, stepReason = progress.StateFailed, fmt.Sprintf("task %s failed: %s", task.ID, res.Reason)
	}
	r.emit(&progress.TaskEvent{
		Step: task.Step, TaskID: task.ID, Frames: task.Frames, State: state, Attempt: 1, Result: res.Event(), Reason: reason,
	})
	r.emitChanges(g, g.Finish(task.ID, state, stepReason), byID)
	return res.Interrupted
}

func (r *Runner) emitChanges(g *Graph, c Changes, byID map[string]Task) {
	for _, x := range c.Cancelled {
		t := byID[x.ID]
		r.emit(&progress.TaskEvent{Step: t.Step, TaskID: t.ID, Frames: t.Frames, State: progress.StateCancelled, Reason: x.Reason})
	}
	r.emitStepStates(c.Steps)
}

func (r *Runner) emitStepStates(changes []StepChange) {
	for _, c := range changes {
		r.emit(&progress.StepEvent{Step: c.Step, State: c.State, Reason: c.Reason})
	}
}

// emit gives an event to the emitter and its line to the run log.
func (r *Runner) emit(e progress.Event) {
	if r.cfg.Emitter != nil {
		r.cfg.Emitter.Emit(e)
	}
	if r.cfg.Log != nil {
		_, _ = io.WriteString(r.cfg.Log, progress.Line(e)+"\n")
	}
}
