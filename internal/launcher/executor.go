package launcher

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/procexec"
)

// ExecSpec is a tool for an Executor to start: the argument vector, exactly the environment, the
// working directory and where its output goes. Its standard input is /dev/null.
type ExecSpec struct {
	Argv   []string
	Env    []string
	Dir    string
	Stdout io.Writer
	Stderr io.Writer
}

// Process is a tool that was started.
type Process interface {
	// Pid is the process id.
	Pid() int
	// Signal sends sig to the process, and to the process alone.
	Signal(sig os.Signal) error
	// Wait waits for the process to end; it answers the same each time it is called.
	Wait() (ExecResult, error)
	// Terminate sends SIGTERM and, if the process is still alive after grace, SIGKILL.
	Terminate(grace time.Duration) error
}

// Executor starts the tools of a launch. It never uses a shell, and an error that wraps
// procexec.ErrNotFound means the program does not exist and nothing was started.
type Executor interface {
	Start(ExecSpec) (Process, error)
}

// NewExecutor returns the Executor over real processes. The tool stays in the launcher's own
// process group, so that a signal sent to the group by the runner reaches it, and it inherits
// the launcher's output when the spec's writers are the launcher's own files.
func NewExecutor() Executor { return systemExecutor{} }

type systemExecutor struct{}

func (systemExecutor) Start(spec ExecSpec) (Process, error) {
	p, err := procexec.Start(procexec.StartSpec{
		Argv: spec.Argv, Env: spec.Env, Dir: spec.Dir, Stdout: spec.Stdout, Stderr: spec.Stderr, SharedGroup: true,
	})
	if err != nil {
		return nil, err
	}
	return systemProcess{p}, nil
}

type systemProcess struct{ p *procexec.Process }

func (s systemProcess) Pid() int                        { return s.p.Pid() }
func (s systemProcess) Signal(sig os.Signal) error      { return s.p.Signal(sig) }
func (s systemProcess) Terminate(g time.Duration) error { return s.p.Terminate(g) }

func (s systemProcess) Wait() (ExecResult, error) {
	status, err := s.p.Wait()
	if err != nil {
		return ExecResult{}, err
	}
	if status.Signal != "" {
		return ExecResult{Signal: status.Signal}, nil
	}
	return ExecResult{Exited: true, ExitCode: status.ExitCode}, nil
}

// isNotFound reports whether err says the program does not exist.
func isNotFound(err error) bool { return errors.Is(err, procexec.ErrNotFound) }

// describeStartError says why a tool did not start.
func describeStartError(argv0 string, err error) string {
	return fmt.Sprintf("cannot start %s: %v", argv0, err)
}
