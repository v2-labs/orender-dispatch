package cli

import (
	"errors"
	"fmt"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/procexec"
	"github.com/v2-labs/orender-dispatch/internal/runner"
)

// NewProcessStarter returns the runner's ProcessStarter over real processes: each starts in a
// process group of its own, so that a signal to the group reaches everything it started.
func NewProcessStarter() runner.ProcessStarter { return processStarter{} }

type processStarter struct{}

type process struct{ p *procexec.Process }

func (processStarter) Start(spec runner.StartSpec) (runner.Process, error) {
	p, err := procexec.Start(procexec.StartSpec{Argv: spec.Argv, Env: spec.Env, Dir: spec.Dir, Stdout: spec.Stdout, Stderr: spec.Stderr})
	if errors.Is(err, procexec.ErrNotFound) {
		return nil, fmt.Errorf("%w: %w", runner.ErrNotFound, err)
	}
	if err != nil {
		return nil, err
	}
	return process{p}, nil
}

func (p process) Wait() (runner.ExitStatus, error) {
	status, err := p.p.Wait()
	if status.Signal != "" {
		return runner.ExitStatus{Signal: status.Signal}, err
	}
	return runner.ExitStatus{Exited: true, ExitCode: status.ExitCode}, err
}

func (p process) Terminate(grace time.Duration) error { return p.p.Terminate(grace) }

// noStarter starts nothing.
type noStarter struct{}

func (noStarter) Start(runner.StartSpec) (runner.Process, error) {
	return nil, errors.New("no process can be started")
}
