package runner

import (
	"context"
	"fmt"
	"io"
	"path"
	"sync"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/progress"
	"github.com/v2-labs/orender-dispatch/internal/runstate"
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
	// Store keeps the state of the run after every attempt; nil keeps none. Opened is what
	// OpenState made of the state an earlier run left, which the run starts from.
	Store  StateStore
	Opened *Opened
}

// Summary is how a run ended.
type Summary struct {
	ExitCode int
	Counts   progress.Counts
	Duration time.Duration
	// StateError is the first error of saving the run state, nil when every save worked. A run
	// goes on when one fails: the exit status is the tasks'.
	StateError error
	// ProgressError is the first error the emitter reported (a progress stream whose reader went
	// away), nil when there was none. The run was cancelled when it came (ProgressFailureLine).
	ProgressError error
	// ProgressCancelled is whether the run was cancelled because of it: false when the failed
	// write came after every task had ended.
	ProgressCancelled bool
}

// Runner runs a graph of tasks.
type Runner struct {
	cfg Config
	// stop cancels the run from inside, and progressErr is why: the first error the emitter
	// reported. Both are set and read by the goroutine of Run alone.
	stop        context.CancelFunc
	progressErr error
}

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
	ctx, r.stop = context.WithCancel(ctx)
	defer r.stop()
	began := r.cfg.Clock.Now()
	steps := g.Steps()
	tasks := g.Tasks()
	r.emit(&progress.RunEvent{
		State: progress.StateStarted, Bundle: r.cfg.Bundle, Processes: r.cfg.Options.Processes,
		Threads: r.cfg.Options.Threads, TasksTotal: len(tasks), Resumed: r.cfg.Opened != nil && r.cfg.Opened.Resumed,
	})
	r.warnings()
	for _, s := range steps {
		r.emit(&progress.StepEvent{Step: s.Name, State: progress.StateQueued, TasksTotal: s.Tasks})
	}
	byID := make(map[string]Task, len(tasks))
	// before is the highest attempt number an earlier run recorded for a task. This run's
	// attempts follow it, and the task has its retries again.
	before := map[string]int{}
	for _, t := range tasks {
		byID[t.ID] = t
		if r.cfg.Opened != nil {
			before[t.ID] = attemptsBefore(r.cfg.Opened.State.Tasks[t.ID])
			if r.cfg.Opened.Resumed {
				// The logs of an attempt that never reached the state are not overwritten.
				before[t.ID] = max(before[t.ID], attemptsOnDisk(r.cfg.RunDir, t))
			}
		}
		r.emit(&progress.TaskEvent{Step: t.Step, TaskID: t.ID, Frames: t.Frames, State: progress.StateQueued})
	}
	keep := newKeeper(r.cfg)
	if r.cfg.Opened != nil {
		for _, id := range r.cfg.Opened.Skip {
			t := byID[id]
			r.emit(&progress.TaskEvent{Step: t.Step, TaskID: id, Frames: t.Frames, State: progress.StateSkipped, Reason: ReasonOutputsMatch})
			r.emitChanges(g, g.Skip(id), byID, nil)
		}
	}

	// A worker sends the result of an attempt; a waiter sends that the back-off after one ended.
	// Both are received by this goroutine alone, which owns the graph and emits every event.
	type finished struct {
		id      string
		n       int
		res     Result
		outputs []runstate.Output
	}
	type due struct {
		id      string
		n       int
		aborted bool
	}
	results := make(chan finished)
	dues := make(chan due)
	var wg sync.WaitGroup
	// running counts the attempts in a process, waiting the tasks in a back-off (they hold no
	// process slot) and pending the retries whose back-off ended and that wait for a slot.
	running, waiting, cancelled, interrupted := 0, 0, false, false
	type retry struct {
		id string
		n  int
	}
	var pending []retry
	// last is the latest attempt of a task that has another one coming.
	type lastAttempt struct {
		n   int
		res Result
	}
	last := map[string]lastAttempt{}
	start := func(task Task, n int) {
		r.emit(r.startedEvent(task, n, before[task.ID]+task.MaxAttempts))
		running++
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := r.attempt(ctx, task, n, r.graceOf(task))
			var outputs []runstate.Output
			if keep != nil && res.Reason == ResultOK {
				var err error
				if outputs, err = describeOutputs(r.cfg.BundleRoot, task); err != nil {
					res.Reason, res.ExitCode, res.Detail = ResultStartError, nil, "recording the outputs: "+err.Error()
				}
			}
			results <- finished{task.ID, n, res, outputs}
		}()
	}
	backoff := func(id string, next int, d time.Duration) {
		waiting++
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case <-r.cfg.Clock.After(d):
				dues <- due{id, next, false}
			case <-ctx.Done():
				dues <- due{id, next, true}
			}
		}()
	}
	// abandon ends a task that was to have another attempt: it was cancelled, with the result of
	// the attempt it had.
	abandon := func(id string) {
		l, t := last[id], byID[id]
		delete(last, id)
		r.emit(&progress.TaskEvent{
			Step: t.Step, TaskID: id, Frames: t.Frames, State: progress.StateCancelled, Attempt: l.n, Result: l.res.Event(), Reason: ReasonUserCancelled,
		})
		keep.cancelled(id)
		r.emitChanges(g, g.Finish(id, progress.StateCancelled, ReasonUserCancelled), byID, keep)
	}
	// cancel ends the run: nothing more starts and what has not started is cancelled.
	cancel := func() {
		cancelled = true
		r.emitChanges(g, g.CancelQueued(ReasonRunCancelled), byID, keep)
		for _, p := range pending {
			abandon(p.id)
		}
		pending = nil
	}
	for !g.Done() {
		if !cancelled && ctx.Err() != nil {
			cancel() // the user's interrupt, or a progress stream that broke
		}
		for !cancelled && running < max(1, r.cfg.Options.Processes) {
			if len(pending) > 0 {
				p := pending[0]
				pending = pending[1:]
				start(byID[p.id], p.n)
				continue
			}
			ready := g.Ready()
			if len(ready) == 0 {
				break
			}
			task := byID[ready[0]]
			r.emitStepStates(g.Begin(task.ID))
			start(task, before[task.ID]+1)
		}
		if running == 0 && waiting == 0 {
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
			task := byID[f.id]
			if f.res.Reason != ResultOK && !f.res.Interrupted && !f.res.Permanent() && f.n < before[task.ID]+task.MaxAttempts {
				wait := Backoff(f.n - before[task.ID])
				ms := wait.Milliseconds()
				r.emit(&progress.TaskEvent{
					Step: task.Step, TaskID: task.ID, Frames: task.Frames, State: progress.StateRetried, Attempt: f.n, Result: f.res.Event(), BackoffMS: &ms,
				})
				last[f.id] = lastAttempt{f.n, f.res}
				keep.attemptEnded(task, f.n, f.res, runstate.TaskRetrying, nil)
				backoff(f.id, f.n+1, wait)
				continue
			}
			if f.res.Interrupted && !cancelled {
				cancel()
			}
			if r.finish(g, keep, task, f.n, f.res, f.outputs, byID) {
				interrupted = true
			}
		case d := <-dues:
			waiting--
			if d.aborted || cancelled || ctx.Err() != nil {
				if !cancelled {
					cancel()
				}
				abandon(d.id)
				continue
			}
			delete(last, d.id)
			pending = append(pending, retry{d.id, d.n})
		case <-done:
			cancel()
		}
	}
	wg.Wait()

	var stateErr error
	if keep != nil {
		stateErr = keep.err
	}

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
	// The one line about a broken progress stream comes last, when it is known whether anything
	// was left to cancel: a write that fails after every task ended cancelled nothing.
	if r.progressErr != nil && r.cfg.Log != nil {
		_, _ = io.WriteString(r.cfg.Log, ProgressFailureLine(r.progressErr, cancelled)+"\n")
	}
	return Summary{
		ExitCode: exit, Counts: counts, Duration: duration, StateError: stateErr,
		ProgressError: r.progressErr, ProgressCancelled: r.progressErr != nil && cancelled,
	}
}

// graceOf is the grace period of a task: --grace, else the step's own.
func (r *Runner) graceOf(task Task) time.Duration {
	if r.cfg.Options.Grace > 0 {
		return r.cfg.Options.Grace
	}
	return task.Grace
}

func (r *Runner) startedEvent(task Task, n, maxAttempts int) *progress.TaskEvent {
	stdout, stderr := attemptLogs(task, n)
	return &progress.TaskEvent{
		Step: task.Step, TaskID: task.ID, Frames: task.Frames, State: progress.StateStarted, Attempt: n, MaxAttempts: maxAttempts,
		Logs: &progress.Logs{Stdout: stdout, Stderr: stderr},
	}
}

// attemptLogs are the paths, relative to the run directory, of the two log files of attempt n.
func attemptLogs(task Task, n int) (stdout, stderr string) {
	name := "task"
	if len(task.Frames) == 1 {
		name = fmt.Sprintf("frame=%d", task.Frames[0])
	}
	prefix := path.Join("logs", task.Step, name)
	return fmt.Sprintf("%s/attempt-%d.stdout.log", prefix, n), fmt.Sprintf("%s/attempt-%d.stderr.log", prefix, n)
}

// finish records the end of a task's last attempt, number n, and emits what it caused. It reports whether
// the attempt was ended because the run was cancelled.
func (r *Runner) finish(g *Graph, keep *keeper, task Task, n int, res Result, outputs []runstate.Output, byID map[string]Task) (interrupted bool) {
	state, reason, stepReason := progress.StateSucceeded, "", ""
	switch {
	case res.Reason == ResultOK:
	case res.Interrupted:
		state, reason, stepReason = progress.StateCancelled, ReasonUserCancelled, ReasonUserCancelled
	default:
		state, stepReason = progress.StateFailed, fmt.Sprintf("task %s failed: %s", task.ID, res.Reason)
	}
	r.emit(&progress.TaskEvent{
		Step: task.Step, TaskID: task.ID, Frames: task.Frames, State: state, Attempt: n, Result: res.Event(), Reason: reason,
	})
	keep.attemptEnded(task, n, res, state, outputs)
	r.emitChanges(g, g.Finish(task.ID, state, stepReason), byID, keep)
	return res.Interrupted
}

// emitChanges emits what a change of the graph caused, and records the tasks it cancelled.
func (r *Runner) emitChanges(g *Graph, c Changes, byID map[string]Task, keep *keeper) {
	var ids []string
	for _, x := range c.Cancelled {
		t := byID[x.ID]
		ids = append(ids, x.ID)
		r.emit(&progress.TaskEvent{Step: t.Step, TaskID: t.ID, Frames: t.Frames, State: progress.StateCancelled, Reason: x.Reason})
	}
	r.emitStepStates(c.Steps)
	keep.cancelled(ids...)
}

func (r *Runner) emitStepStates(changes []StepChange) {
	for _, c := range changes {
		r.emit(&progress.StepEvent{Step: c.Step, State: c.State, Reason: c.Reason})
	}
}

// emit gives an event to the emitter and its line to the run log. An emitter that can fail (it has
// an Err method) is asked after each event: the first error cancels the run, as an interrupt
// does. Run writes the one line about it to the run log when it ends.
func (r *Runner) emit(e progress.Event) {
	if r.cfg.Emitter != nil {
		r.cfg.Emitter.Emit(e)
		if f, ok := r.cfg.Emitter.(interface{ Err() error }); ok && r.progressErr == nil {
			if err := f.Err(); err != nil {
				r.progressErr = err
				r.stop()
			}
		}
	}
	if r.cfg.Log != nil {
		_, _ = io.WriteString(r.cfg.Log, progress.Line(e)+"\n")
	}
}

// ProgressFailureLine is the one line that says the progress stream broke, and that the run was
// cancelled because of it when cancelled is true.
func ProgressFailureLine(err error, cancelled bool) string {
	line := fmt.Sprintf("orender-dispatch run: the progress output failed (%v)", err)
	if cancelled {
		line += "; the run is cancelled"
	}
	return line
}
