package teststub

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// ErrNotFound is what a Starter returns, wrapped or not, for a program that does not exist.
var ErrNotFound = errors.New("teststub: program not found")

// Spec is what a Starter starts: an argument vector, exactly the environment the process is to
// see, a working directory ("" for the caller's) and where its output goes.
type Spec struct {
	Argv   []string
	Env    []string
	Dir    string
	Stdout io.Writer
	Stderr io.Writer
}

// Result is how a process ended: Exited with its ExitCode, or, with Exited false, killed by the
// signal named in Signal ("SIGKILL").
type Result struct {
	Exited   bool
	ExitCode int
	Signal   string
}

// Proc is a started process.
type Proc interface {
	// Wait waits for the process to end. It may be called more than once and always answers the
	// same.
	Wait() (Result, error)
	// Terminate sends SIGTERM and, if the process is still alive after grace, SIGKILL; it returns
	// when the process is gone.
	Terminate(grace time.Duration) error
}

// Starter starts processes. The runner's ProcessStarter and the launcher's Executor are adapted
// to it by the tests of their consumers.
type Starter interface {
	// Start starts the process, or fails with an error that errors.Is ErrNotFound when the
	// program does not exist, in which case it starts nothing.
	Start(Spec) (Proc, error)
}

// BehaviourKind is what the stub program does.
type BehaviourKind int

// The behaviours of the suite.
const (
	// BehaveExit ends with the exit code of Behaviour.Exit.
	BehaveExit BehaviourKind = iota
	// BehaveSignal dies by the signal named in Behaviour.Signal.
	BehaveSignal
	// BehaveHang runs until it is signalled.
	BehaveHang
	// BehaveIgnoreTerm runs until it is killed: it ignores SIGTERM.
	BehaveIgnoreTerm
	// BehaveNotFound is a program that does not exist.
	BehaveNotFound
)

// Behaviour is the behaviour a Starter is built to show the suite. A fake starter, which does
// not run a program, takes its behaviour from it; a real one ignores it, because the program
// the suite starts is a stub that does this by itself.
type Behaviour struct {
	Kind   BehaviourKind
	Exit   int
	Signal string
}

// ContractCase is one assertion of the process contract.
type ContractCase struct {
	Name string
	// Check runs the case against the starters newStarter makes and returns what is wrong, or nil.
	Check func(t testing.TB, newStarter func(testing.TB, Behaviour) Starter) error
}

// ContractCases are the assertions of the process contract. ProcessContract runs them; a test of
// the suite itself runs them against starters that are wrong, to see that they notice.
func ContractCases() []ContractCase {
	return []ContractCase{
		{"reports the exit code exactly", checkExitCode},
		{"reports death by a signal and no exit code", checkSignal},
		{"a missing program is ErrNotFound and starts nothing", checkNotFound},
		{"Wait answers the same twice", checkWaitTwice},
		{"Terminate ends a hanging process", checkTerminateHang},
		{"Terminate ends a process that ignores SIGTERM only after the grace period", checkTerminateIgnoring},
		{"the process sees exactly the environment given", checkEnvironment},
		{"stdout and stderr land in the files given", checkOutputFiles},
	}
}

// ProcessContract asserts the process contract (constitution III, Liskov) of every Starter that
// newStarter makes: that it reports exit codes and signals exactly, reports a missing program as
// ErrNotFound and starts nothing, answers Wait the same each time, ends a hanging process on
// Terminate, ends one that ignores SIGTERM only after the grace period, gives the process
// exactly the environment it was given, and puts its output in the files given.
func ProcessContract(t *testing.T, newStarter func(t *testing.T, b Behaviour) Starter) {
	t.Helper()
	adapt := func(tb testing.TB, b Behaviour) Starter {
		tt, ok := tb.(*testing.T)
		if !ok {
			tb.Fatalf("teststub: ProcessContract needs a *testing.T")
		}
		return newStarter(tt, b)
	}
	for _, c := range ContractCases() {
		t.Run(c.Name, func(t *testing.T) {
			if err := c.Check(t, adapt); err != nil {
				t.Error(err)
			}
		})
	}
}

// startWait is how long a case waits for a started stub to record itself before it goes on
// regardless (a starter that is wrong may never start one).
const startWait = 2 * time.Second

// scene is one run of the stub program under a starter.
type scene struct {
	starter Starter
	spec    Spec
	record  string
	stdout  string
	stderr  string
}

// newScene prepares a run of the stub orender with the behaviour b and the script, in a
// directory of its own: a spec whose environment is exactly the script, the record, a PATH that
// holds the stub and the extra variables, and output files.
func newScene(t testing.TB, newStarter func(testing.TB, Behaviour) Starter, b Behaviour, script Script, extraEnv ...string) (*scene, error) {
	t.Helper()
	dir := t.TempDir()
	LinkTools(t, dir, "orender")
	record := filepath.Join(t.TempDir(), "record.jsonl")
	out := t.TempDir()
	stdout, stderr := filepath.Join(out, "stdout.log"), filepath.Join(out, "stderr.log")
	outFile, err := os.Create(stdout)
	if err != nil {
		return nil, err
	}
	errFile, err := os.Create(stderr)
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() { outFile.Close(); errFile.Close() })
	env := append([]string{"PATH=" + dir, EnvScript + "=" + NewScript(t, script), EnvRecord + "=" + record}, extraEnv...)
	return &scene{
		starter: newStarter(t, b),
		spec:    Spec{Argv: []string{filepath.Join(dir, "orender"), "a.rib"}, Env: env, Dir: out, Stdout: outFile, Stderr: errFile},
		record:  record, stdout: stdout, stderr: stderr,
	}, nil
}

// start starts the scene's process and makes sure it is stopped when the case is over.
func (s *scene) start(t testing.TB) (Proc, error) {
	p, err := s.starter.Start(s.spec)
	if err != nil {
		return nil, fmt.Errorf("Start: %w", err)
	}
	t.Cleanup(func() { _ = p.Terminate(0) })
	return p, nil
}

// waitStarted waits until the stub has recorded its start.
func (s *scene) waitStarted(t testing.TB) {
	for deadline := time.Now().Add(startWait); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if len(ReadRecords(t, s.record)) > 0 {
			return
		}
	}
}

func checkExitCode(t testing.TB, newStarter func(testing.TB, Behaviour) Starter) error {
	for _, code := range []int{0, 1, 3, 255} {
		s, err := newScene(t, newStarter, Behaviour{Kind: BehaveExit, Exit: code}, Script{Exit: code})
		if err != nil {
			return err
		}
		p, err := s.start(t)
		if err != nil {
			return err
		}
		got, err := p.Wait()
		if err != nil {
			return fmt.Errorf("Wait: %w", err)
		}
		if want := (Result{Exited: true, ExitCode: code}); got != want {
			return fmt.Errorf("a process that exits with %d was reported as %+v, want %+v", code, got, want)
		}
	}
	return nil
}

func checkSignal(t testing.TB, newStarter func(testing.TB, Behaviour) Starter) error {
	for _, name := range []string{"SIGKILL", "SIGTERM"} {
		s, err := newScene(t, newStarter, Behaviour{Kind: BehaveSignal, Signal: name}, Script{DieBySignal: name})
		if err != nil {
			return err
		}
		p, err := s.start(t)
		if err != nil {
			return err
		}
		got, err := p.Wait()
		if err != nil {
			return fmt.Errorf("Wait: %w", err)
		}
		if want := (Result{Signal: name}); got != want {
			return fmt.Errorf("a process killed by %s was reported as %+v, want %+v (a signal and no exit code)", name, got, want)
		}
	}
	return nil
}

func checkNotFound(t testing.TB, newStarter func(testing.TB, Behaviour) Starter) error {
	record := filepath.Join(t.TempDir(), "record.jsonl")
	spec := Spec{Argv: []string{"no-such-program-xyz"}, Env: []string{"PATH=" + t.TempDir(), EnvRecord + "=" + record}}
	p, err := newStarter(t, Behaviour{Kind: BehaveNotFound}).Start(spec)
	if !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("Start of a missing program: error %v, want one that is ErrNotFound", err)
	}
	if p != nil {
		return fmt.Errorf("Start of a missing program returned a process")
	}
	if n := len(ReadRecords(t, record)); n != 0 {
		return fmt.Errorf("a missing program left %d records: something was started", n)
	}
	return nil
}

func checkWaitTwice(t testing.TB, newStarter func(testing.TB, Behaviour) Starter) error {
	s, err := newScene(t, newStarter, Behaviour{Kind: BehaveExit, Exit: 3}, Script{Exit: 3})
	if err != nil {
		return err
	}
	p, err := s.start(t)
	if err != nil {
		return err
	}
	first, err := p.Wait()
	if err != nil {
		return fmt.Errorf("Wait: %w", err)
	}
	second, err := p.Wait()
	if err != nil || second != first {
		return fmt.Errorf("a second Wait gave %+v, %v; the first gave %+v", second, err, first)
	}
	return nil
}

func checkTerminateHang(t testing.TB, newStarter func(testing.TB, Behaviour) Starter) error {
	s, err := newScene(t, newStarter, Behaviour{Kind: BehaveHang}, Script{Hang: true, HangSeconds: 60})
	if err != nil {
		return err
	}
	p, err := s.start(t)
	if err != nil {
		return err
	}
	s.waitStarted(t)
	grace := 1500 * time.Millisecond
	started := time.Now()
	if err := p.Terminate(grace); err != nil {
		return fmt.Errorf("Terminate: %w", err)
	}
	if elapsed := time.Since(started); elapsed >= grace {
		return fmt.Errorf("Terminate of a process that ends on SIGTERM took %v, the whole grace period of %v", elapsed, grace)
	}
	got, err := p.Wait()
	if err != nil {
		return fmt.Errorf("Wait: %w", err)
	}
	if want := (Result{Signal: "SIGTERM"}); got != want {
		return fmt.Errorf("after Terminate the process was reported as %+v, want %+v", got, want)
	}
	return nil
}

func checkTerminateIgnoring(t testing.TB, newStarter func(testing.TB, Behaviour) Starter) error {
	s, err := newScene(t, newStarter, Behaviour{Kind: BehaveIgnoreTerm}, Script{Hang: true, HangSeconds: 60, IgnoreSIGTERM: true})
	if err != nil {
		return err
	}
	p, err := s.start(t)
	if err != nil {
		return err
	}
	s.waitStarted(t)
	grace := 400 * time.Millisecond
	started := time.Now()
	if err := p.Terminate(grace); err != nil {
		return fmt.Errorf("Terminate: %w", err)
	}
	elapsed := time.Since(started)
	if elapsed < grace {
		return fmt.Errorf("Terminate ended a process that ignores SIGTERM after %v, before the grace period of %v", elapsed, grace)
	}
	if elapsed > grace+5*time.Second {
		return fmt.Errorf("Terminate took %v for a grace period of %v", elapsed, grace)
	}
	got, err := p.Wait()
	if err != nil {
		return fmt.Errorf("Wait: %w", err)
	}
	if want := (Result{Signal: "SIGKILL"}); got != want {
		return fmt.Errorf("after the grace period the process was reported as %+v, want %+v", got, want)
	}
	return nil
}

func checkEnvironment(t testing.TB, newStarter func(testing.TB, Behaviour) Starter) error {
	t.Setenv("HOME", "/home/the-test-process")
	s, err := newScene(t, newStarter, Behaviour{Kind: BehaveExit}, Script{RecordEnv: []string{"HOME", "SUITE_VALUE"}}, "SUITE_VALUE=kept")
	if err != nil {
		return err
	}
	p, err := s.start(t)
	if err != nil {
		return err
	}
	if _, err := p.Wait(); err != nil {
		return fmt.Errorf("Wait: %w", err)
	}
	records := ReadRecords(t, s.record)
	if len(records) != 1 {
		return fmt.Errorf("the process recorded %d starts, want 1", len(records))
	}
	if env := records[0].Env; len(env) != 1 || env["SUITE_VALUE"] != "kept" {
		return fmt.Errorf("the process saw %v, want exactly SUITE_VALUE=kept and nothing of the caller's HOME", env)
	}
	return nil
}

func checkOutputFiles(t testing.TB, newStarter func(testing.TB, Behaviour) Starter) error {
	s, err := newScene(t, newStarter, Behaviour{Kind: BehaveExit}, Script{Stdout: "out text\n", Stderr: "err text\n"})
	if err != nil {
		return err
	}
	p, err := s.start(t)
	if err != nil {
		return err
	}
	if _, err := p.Wait(); err != nil {
		return fmt.Errorf("Wait: %w", err)
	}
	for path, want := range map[string]string{s.stdout: "out text\n", s.stderr: "err text\n"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			return fmt.Errorf("%s holds %q (%v), want %q", filepath.Base(path), got, err, want)
		}
	}
	return nil
}
