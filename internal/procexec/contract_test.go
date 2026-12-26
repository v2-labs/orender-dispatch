package procexec

import (
	"errors"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// contractStarter adapts Start to the starter of the process contract.
type contractStarter struct{}

type contractProc struct{ p *Process }

func (contractStarter) Start(spec teststub.Spec) (teststub.Proc, error) {
	p, err := Start(StartSpec{Argv: spec.Argv, Env: spec.Env, Dir: spec.Dir, Stdout: spec.Stdout, Stderr: spec.Stderr})
	if errors.Is(err, ErrNotFound) {
		return nil, errors.Join(teststub.ErrNotFound, err)
	}
	if err != nil {
		return nil, err
	}
	return contractProc{p}, nil
}

func (c contractProc) Wait() (teststub.Result, error) {
	status, err := c.p.Wait()
	if err != nil {
		return teststub.Result{}, err
	}
	if status.Signal != "" {
		return teststub.Result{Signal: status.Signal}, nil
	}
	return teststub.Result{Exited: true, ExitCode: status.ExitCode}, nil
}

func (c contractProc) Terminate(grace time.Duration) error { return c.p.Terminate(grace) }

func TestStartMeetsTheProcessContract(t *testing.T) {
	teststub.ProcessContract(t, func(*testing.T, teststub.Behaviour) teststub.Starter { return contractStarter{} })
}
