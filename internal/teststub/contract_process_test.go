package teststub

import (
	"errors"
	"testing"
	"time"
)

var errPlain = errors.New("not found, but not as ErrNotFound")

// simulatedStarter is a starter that runs nothing: it answers from the script it is given.
type simulatedStarter struct{}

func (simulatedStarter) Start(spec Spec) (Proc, error) { return StartSimulated(spec) }

func goodStarter(testing.TB, Behaviour) Starter { return simulatedStarter{} }

// brokenProc reports exit 0 for everything, never a signal, and ends at once.
type brokenProc struct{}

func (brokenProc) Wait() (Result, error)         { return Result{Exited: true}, nil }
func (brokenProc) Terminate(time.Duration) error { return nil }

// brokenStarter reports exit 0 for every behaviour and never a signal, finds every program and
// writes nothing.
type brokenStarter struct{}

func (brokenStarter) Start(Spec) (Proc, error) { return brokenProc{}, nil }

func TestProcessContractHoldsForAConformingStarter(t *testing.T) {
	ProcessContract(t, func(t *testing.T, b Behaviour) Starter { return goodStarter(t, b) })
}

func TestProcessContractHasTheCasesOfTheTask(t *testing.T) {
	var names []string
	for _, c := range ContractCases() {
		names = append(names, c.Name)
	}
	for _, want := range []string{
		"reports the exit code exactly", "reports death by a signal and no exit code",
		"a missing program is ErrNotFound and starts nothing", "Wait answers the same twice",
		"Terminate ends a hanging process", "Terminate ends a process that ignores SIGTERM only after the grace period",
		"the process sees exactly the environment given", "stdout and stderr land in the files given",
	} {
		found := false
		for _, name := range names {
			found = found || name == want
		}
		if !found {
			t.Errorf("no case %q in %v", want, names)
		}
	}
}

// TestProcessContractFailsOnABrokenStarter makes the suite fail on a starter that is wrong, so
// that the suite cannot pass for lack of assertions: each case that a broken starter violates
// must report it.
func TestProcessContractFailsOnABrokenStarter(t *testing.T) {
	broken := func(testing.TB, Behaviour) Starter { return brokenStarter{} }
	violated := map[string]bool{}
	for _, c := range ContractCases() {
		if err := c.Check(t, broken); err != nil {
			violated[c.Name] = true
		}
	}
	for _, name := range []string{
		"reports death by a signal and no exit code",
		"a missing program is ErrNotFound and starts nothing",
		"Terminate ends a process that ignores SIGTERM only after the grace period",
		"the process sees exactly the environment given",
		"stdout and stderr land in the files given",
	} {
		if !violated[name] {
			t.Errorf("the broken starter passed the case %q", name)
		}
	}
}

type mutant struct {
	name  string
	wrap  func(Starter) Starter
	cases []string // the cases that must catch it
}

type funcStarter func(Spec) (Proc, error)

func (f funcStarter) Start(s Spec) (Proc, error) { return f(s) }

type killNowProc struct{ Proc }

// Terminate kills at once, without waiting out a grace period.
func (p killNowProc) Terminate(time.Duration) error { return p.Proc.Terminate(0) }

type fixedExit struct{ Proc }

func (p fixedExit) Wait() (Result, error) {
	r, err := p.Proc.Wait()
	if r.Exited && r.ExitCode != 0 {
		r.ExitCode = 1
	}
	return r, err
}

func TestProcessContractFailsOnTargetedMutants(t *testing.T) {
	mutants := []mutant{
		{"inherits the environment of the caller", func(s Starter) Starter {
			return funcStarter(func(spec Spec) (Proc, error) {
				spec.Env = append(append([]string{}, spec.Env...), "HOME="+t.TempDir())
				return s.Start(spec)
			})
		}, []string{"the process sees exactly the environment given"}},
		{"escalates to SIGKILL without waiting for the grace period", func(s Starter) Starter {
			return funcStarter(func(spec Spec) (Proc, error) {
				p, err := s.Start(spec)
				if err != nil {
					return nil, err
				}
				return killNowProc{p}, nil
			})
		}, []string{"Terminate ends a process that ignores SIGTERM only after the grace period"}},
		{"squeezes every non-zero exit code to 1", func(s Starter) Starter {
			return funcStarter(func(spec Spec) (Proc, error) {
				p, err := s.Start(spec)
				if err != nil {
					return nil, err
				}
				return fixedExit{p}, nil
			})
		}, []string{"reports the exit code exactly"}},
		{"reports a missing program as a plain error", func(s Starter) Starter {
			return funcStarter(func(spec Spec) (Proc, error) {
				p, err := s.Start(spec)
				if err != nil {
					return nil, errPlain
				}
				return p, nil
			})
		}, []string{"a missing program is ErrNotFound and starts nothing"}},
	}
	for _, m := range mutants {
		t.Run(m.name, func(t *testing.T) {
			newStarter := func(testing.TB, Behaviour) Starter { return m.wrap(simulatedStarter{}) }
			caught := map[string]bool{}
			for _, c := range ContractCases() {
				if err := c.Check(t, newStarter); err != nil {
					caught[c.Name] = true
				}
			}
			for _, name := range m.cases {
				if !caught[name] {
					t.Errorf("the case %q did not catch the mutant", name)
				}
			}
		})
	}
}
