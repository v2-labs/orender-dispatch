package runner

import (
	"errors"
	"fmt"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/pathmap"
)

// defaultThreads is the thread count of a task when neither --threads nor ThreadsPerTask says.
const defaultThreads = 2

// The bounds of the grace period (contracts/cli.md).
const (
	minGrace = time.Second
	maxGrace = 600 * time.Second
)

// ErrUsage marks options that are wrong as asked. The command line maps it to exit status 2.
var ErrUsage = errors.New("runner: usage")

// OptionsInput is what the command line gave: a zero Processes, Threads, ParamThreads,
// ThreadsPerTask or Grace is "not given". ThreadsPerTask is the value parameter_values.json
// holds, a default; ParamThreads is --param ThreadsPerTask, the user's own. Cores is the number
// of CPUs of the machine.
type OptionsInput struct {
	Processes, Threads, ThreadsPerTask int
	// ParamThreads is ThreadsPerTask as --param gave it, which is the user's own choice like
	// --threads, which wins over it.
	ParamThreads   int
	Oversubscribe  bool
	Timeout, Grace time.Duration
	Cores          int
	// Retries is the number of attempts after the first (--retries). A task has Retries + 1.
	Retries int
	// RunDir is --run-dir as given ("" is <bundle>/run) and Restart is --restart.
	RunDir  string
	Restart bool
	// The three --allow options of run: each permits one kind of flagged code (FR-047).
	AllowRunProgram, AllowDynamicLoad, AllowNativeCode bool
	// PathMapping is the rules of --path-mapping, nil for none.
	PathMapping *pathmap.Rules
}

// Options are the resolved concurrency and timing of a run. A Grace of zero means each task's
// own notifyPeriodInSeconds.
type Options struct {
	Processes, Threads int
	Oversubscribe      bool
	// Oversubscribed is true when Processes times Threads exceeds the cores, which only
	// Oversubscribe permits.
	Oversubscribed bool
	Timeout, Grace time.Duration
	Cores          int
	// Retries is the number of attempts after the first one that a failed task gets.
	Retries int
	// RunDir is where the run's state and logs go, as the user gave it; empty means the default,
	// <bundle>/run. Restart discards the state of an earlier run. Neither is checked here: the
	// command line resolves the directory and opens the state.
	RunDir  string
	Restart bool
	// AllowRunProgram, AllowDynamicLoad and AllowNativeCode are the run's permissions for the
	// flagged code of its bundle: Procedural "RunProgram", Procedural "DynamicLoad", and native
	// files and Display types that no install list holds.
	AllowRunProgram, AllowDynamicLoad, AllowNativeCode bool
	// PathMapping is the rules the run's PATH parameters are mapped with, nil for none. The
	// runner warns once when any of them is a WINDOWS rule, which never matches.
	PathMapping *pathmap.Rules
}

// ResolveOptions applies the rules of data-model.md "Options".
//
// The thread count is --threads, else --param ThreadsPerTask, else the bundle's ThreadsPerTask,
// else 2, and the process count is the number of such tasks the cores hold, at least 1. When
// nobody supplied either number (only the bundle's value or the built-in 2 stands) and the
// product would exceed the cores (fewer cores than threads), the defaults degrade to one process
// of as many threads as there are cores, with no error and no warning (A-3). A product above the
// cores that involves a number the user supplied, --processes, --threads or --param
// ThreadsPerTask, is a usage error unless Oversubscribe is set.
func ResolveOptions(in OptionsInput) (Options, error) {
	switch {
	case in.Cores < 1:
		return Options{}, usagef("the number of cores is unknown (%d)", in.Cores)
	case in.Processes < 0, in.Threads < 0, in.ParamThreads < 0:
		return Options{}, usagef("--processes and --threads must be at least 1")
	case in.Retries < 0:
		return Options{}, usagef("--retries must not be negative")
	case in.Timeout < 0:
		return Options{}, usagef("--timeout must not be negative")
	case in.Grace != 0 && (in.Grace < minGrace || in.Grace > maxGrace):
		return Options{}, usagef("--grace must be between %v and %v, found %v", minGrace, maxGrace, in.Grace)
	}
	threads := defaultThreads
	switch {
	case in.Threads > 0:
		threads = in.Threads
	case in.ParamThreads > 0:
		threads = in.ParamThreads
	case in.ThreadsPerTask > 0:
		threads = in.ThreadsPerTask
	}
	suppliedByUser := in.Processes > 0 || in.Threads > 0 || in.ParamThreads > 0
	processes := in.Processes
	if processes == 0 {
		processes = max(1, in.Cores/threads)
	}
	out := Options{Oversubscribe: in.Oversubscribe, Timeout: in.Timeout, Grace: in.Grace, Cores: in.Cores, Retries: in.Retries, RunDir: in.RunDir, Restart: in.Restart,
		AllowRunProgram: in.AllowRunProgram, AllowDynamicLoad: in.AllowDynamicLoad, AllowNativeCode: in.AllowNativeCode, PathMapping: in.PathMapping}
	if processes*threads > in.Cores {
		switch {
		case !suppliedByUser:
			processes, threads = 1, min(threads, in.Cores)
		case !in.Oversubscribe:
			return Options{}, usagef("%d processes of %d threads exceed the %d cores: lower them, or give --oversubscribe", processes, threads, in.Cores)
		default:
			out.Oversubscribed = true
		}
	}
	out.Processes, out.Threads = processes, threads
	return out, nil
}

func usagef(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUsage, fmt.Sprintf(format, args...))
}
