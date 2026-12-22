package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// attempt runs attempt number n of a task: the launcher, in a process group of its own, with its
// output in the attempt's log files, and judges how it ended.
func (r *Runner) attempt(ctx context.Context, task Task, n int, grace time.Duration) Result {
	res := Result{Started: r.cfg.Clock.Now()}
	finish := func(reason, detail string) Result {
		res.Reason, res.Detail, res.Ended = reason, detail, r.cfg.Clock.Now()
		return res
	}
	stdout, stderr, err := r.openLogs(task, n)
	if err != nil {
		return finish(ResultStartError, err.Error())
	}
	defer stdout.Close()
	defer stderr.Close()

	proc, err := r.cfg.Starter.Start(StartSpec{
		Argv: r.argv(task), Env: r.cfg.Environ, Dir: r.cfg.BundleRoot, Stdout: stdout, Stderr: stderr,
	})
	if errors.Is(err, ErrNotFound) {
		return finish(ResultLauncherNotFound, err.Error())
	}
	if err != nil {
		return finish(ResultStartError, err.Error())
	}
	status, how := r.await(ctx, proc, grace)
	res.Ended = r.cfg.Clock.Now()
	if how.err != nil {
		res.Reason, res.Detail = ResultStartError, how.err.Error()
		return res
	}
	r.judge(&res, status, how, task)
	return res
}

// argv is the task's command with the launcher replaced by the runner's own executable.
func (r *Runner) argv(task Task) []string {
	argv := append([]string(nil), task.Argv...)
	if len(argv) > 0 && argv[0] == launcherName && r.cfg.Executable != "" {
		argv[0] = r.cfg.Executable
	}
	return argv
}

// openLogs opens the attempt's two log files, creating their directory.
func (r *Runner) openLogs(task Task, n int) (stdout, stderr *os.File, err error) {
	name := "task"
	if len(task.Frames) == 1 {
		name = fmt.Sprintf("frame=%d", task.Frames[0])
	}
	dir := filepath.Join(r.cfg.RunDir, "logs", task.Step, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("creating the log directory: %w", err)
	}
	stdout, err = os.Create(filepath.Join(dir, fmt.Sprintf("attempt-%d.stdout.log", n)))
	if err != nil {
		return nil, nil, fmt.Errorf("creating a log file: %w", err)
	}
	stderr, err = os.Create(filepath.Join(dir, fmt.Sprintf("attempt-%d.stderr.log", n)))
	if err != nil {
		stdout.Close()
		return nil, nil, fmt.Errorf("creating a log file: %w", err)
	}
	return stdout, stderr, nil
}

// judge maps how the launcher ended to a reason. The runner's own deadline comes first, then the
// run's cancellation, and only then the launcher's exit code: the launcher exits 27 on any
// SIGTERM, including the one the runner sends for a timeout.
func (r *Runner) judge(res *Result, status ExitStatus, how waited, task Task) {
	switch {
	case how.timedOut:
		res.Reason = ResultTimeout
		return
	case how.cancelled:
		res.Reason, res.Interrupted = ResultCancelled, true
		return
	case !status.Exited:
		res.Reason, res.Signal = ResultSignal, status.Signal
		return
	}
	code := status.ExitCode
	res.LauncherExitCode = &code
	switch code {
	case launcherOK:
		res.Reason, res.ExitCode = ResultOK, ptr(0)
	case launcherUsage, launcherConfig:
		res.Reason, res.Detail = ResultConfig, fmt.Sprintf("the launcher exited %d", code)
	case launcherNotFound:
		res.Reason = ResultOpenRenderNotFound
	case launcherExit1:
		res.Reason, res.ExitCode = ResultExit1, ptr(1)
	case launcherExit255:
		res.Reason, res.ExitCode = ResultExit255, ptr(255)
	case launcherExitOther:
		res.Reason = ResultExitNonzero
	case launcherSignal:
		res.Reason = ResultSignal
	case launcherMissingOutput:
		res.Reason, res.ExitCode = ResultMissingOutput, ptr(0)
		res.Files = r.outputProblems(task, false)
	case launcherEmptyOutput:
		res.Reason, res.ExitCode = ResultEmptyOutput, ptr(0)
		res.Files = r.outputProblems(task, true)
	case launcherCancelled:
		res.Reason = ResultCancelled
	default:
		res.Reason, res.Detail = ResultStartError, fmt.Sprintf("the launcher exited with the unknown code %d", code)
	}
}

func ptr(n int) *int { return &n }

// outputProblems lists the expected outputs that are missing, or, when empty is true, the ones
// that exist with no content.
func (r *Runner) outputProblems(task Task, empty bool) []string {
	files := []string{}
	for _, rel := range task.ExpectedOutputs {
		info, err := os.Stat(filepath.Join(r.cfg.BundleRoot, filepath.FromSlash(rel)))
		switch {
		case err != nil && !empty:
			files = append(files, rel)
		case err == nil && empty && info.Size() == 0:
			files = append(files, rel)
		}
	}
	return files
}
