package runner

import (
	"context"
	"time"
)

// waited says how a wait ended apart from the process's own status.
type waited struct {
	// timedOut: the attempt's deadline passed and the runner ended the process.
	timedOut bool
	// cancelled: the run's context was cancelled and the runner ended the process.
	cancelled bool
	err       error
}

type waitResult struct {
	status ExitStatus
	err    error
}

// await waits for the process to end. If the attempt's deadline (Options.Timeout) passes, or ctx
// is cancelled, first the flag that says why is set and then the process is terminated: SIGTERM
// to its group, SIGKILL after grace if anything is left. The flag, not the status, tells the
// reason afterwards, because the launcher exits 27 on any SIGTERM, the runner's own included.
// The goroutine that waits ends before await returns.
func (r *Runner) await(ctx context.Context, proc Process, grace time.Duration) (ExitStatus, waited) {
	done := make(chan waitResult, 1)
	go func() {
		status, err := proc.Wait()
		done <- waitResult{status, err}
	}()
	var deadline <-chan time.Time
	if d := r.cfg.Options.Timeout; d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		deadline = timer.C
	}
	var how waited
	select {
	case res := <-done:
		return res.status, waited{err: res.err}
	case <-deadline:
		how.timedOut = true
	case <-ctx.Done():
		// The deadline wins when both have passed.
		select {
		case <-deadline:
			how.timedOut = true
		default:
			how.cancelled = true
		}
	}
	terminateErr := proc.Terminate(grace)
	res := <-done
	how.err = res.err
	if how.err == nil {
		how.err = terminateErr
	}
	return res.status, how
}
