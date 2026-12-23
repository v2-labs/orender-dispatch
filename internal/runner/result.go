package runner

import (
	"time"

	"github.com/v2-labs/orender-dispatch/internal/progress"
)

// The reasons an attempt ends (contracts/progress-events.md, result.reason). The launcher's own
// vocabulary uses hyphens; these are the runner's.
const (
	ResultOK                 = "ok"
	ResultExit1              = "exit_1"
	ResultExit255            = "exit_255"
	ResultExitNonzero        = "exit_nonzero"
	ResultSignal             = "signal"
	ResultTimeout            = "timeout"
	ResultMissingOutput      = "missing_output"
	ResultEmptyOutput        = "empty_output"
	ResultOpenRenderNotFound = "openrender_not_found"
	ResultLauncherNotFound   = "launcher_not_found"
	ResultConfig             = "config"
	ResultCancelled          = "cancelled"
	ResultStartError         = "start_error"
)

// The exit codes of the launcher (contracts/launcher.md). The runner keeps its own copy: it maps
// a code to a reason and imports neither the launcher nor the process package.
const (
	launcherOK            = 0
	launcherUsage         = 2
	launcherConfig        = 3
	launcherNotFound      = 20
	launcherExit1         = 21
	launcherExit255       = 22
	launcherExitOther     = 23
	launcherSignal        = 24
	launcherMissingOutput = 25
	launcherEmptyOutput   = 26
	launcherCancelled     = 27
)

// launcherName is the command a template runs, which the local runner replaces with its own
// executable (P-21).
const launcherName = "orender-dispatch"

// Result is how an attempt ended.
type Result struct {
	Reason string
	// ExitCode is orender's exit status when the launcher's code tells it, else nil.
	ExitCode *int
	// Signal is the signal that killed the launcher itself, if one did.
	Signal string
	// LauncherExitCode is the launcher's own exit code, nil when it did not exit.
	LauncherExitCode *int
	// Files are the missing or empty outputs of a missing_output or empty_output attempt.
	Files []string
	// Interrupted is true when the runner ended the attempt because the run's context was
	// cancelled. A launcher that says "cancelled" (exit 27) with this false was not asked to.
	Interrupted bool
	// Detail says more about start_error and config, for the run log.
	Detail         string
	Started, Ended time.Time
}

// Permanent reports a failure that another attempt cannot change: openRender is not there, the
// launcher's configuration is wrong, or the launcher itself is missing (FR-038). Such a task
// fails at once, with no retry and no back-off.
func (r Result) Permanent() bool {
	switch r.Reason {
	case ResultOpenRenderNotFound, ResultConfig, ResultLauncherNotFound:
		return true
	}
	return false
}

// Duration is how long the attempt took.
func (r Result) Duration() time.Duration { return r.Ended.Sub(r.Started) }

// Event is the result as a progress event field.
func (r Result) Event() *progress.Result {
	out := &progress.Result{
		Reason: r.Reason, ExitCode: r.ExitCode, LauncherExitCode: r.LauncherExitCode, Files: r.Files,
		Started: progress.Time(r.Started), Ended: progress.Time(r.Ended), DurationMS: r.Duration().Milliseconds(),
	}
	if out.Files == nil {
		out.Files = []string{}
	}
	if r.Signal != "" {
		signal := r.Signal
		out.Signal = &signal
	}
	return out
}
