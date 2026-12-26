package runner

import (
	"errors"
	"io"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/progress"
)

// ErrNotFound is what a ProcessStarter returns, wrapped or not, for a program that does not
// exist. Nothing was started.
var ErrNotFound = errors.New("runner: program not found")

// StartSpec is a process to start: an argument vector, exactly the environment it sees, its
// working directory and where its output goes. Its standard input is /dev/null, and it runs in a
// process group of its own, so that a signal to the group reaches everything it started.
type StartSpec struct {
	Argv   []string
	Env    []string
	Dir    string
	Stdout io.Writer
	Stderr io.Writer
}

// ExitStatus is how a process ended: Exited with ExitCode, or, with Exited false, killed by the
// signal named in Signal.
type ExitStatus struct {
	Exited   bool
	ExitCode int
	Signal   string
}

// Process is a started process.
type Process interface {
	// Wait waits for the process to end. It may be called more than once and always answers the
	// same.
	Wait() (ExitStatus, error)
	// Terminate sends SIGTERM to the process's group and, if anything of it is alive after
	// grace, SIGKILL; it returns when the process is gone.
	Terminate(grace time.Duration) error
}

// ProcessStarter starts processes without a shell.
type ProcessStarter interface {
	Start(StartSpec) (Process, error)
}

// Clock tells the time and waits.
type Clock interface {
	Now() time.Time
	// After returns a channel that receives once d has passed. The back-off between two attempts
	// waits on it, so a test clock that returns at once never sleeps.
	After(d time.Duration) <-chan time.Time
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func (systemClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// Emitter receives the progress events of a run. Run emits from one goroutine.
type Emitter interface {
	Emit(progress.Event)
}
