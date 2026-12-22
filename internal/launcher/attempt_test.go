package launcher

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/procexec"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// fakeExecutor is an Executor that runs nothing: it answers from the stub script in the
// environment it is given, and lets a test act when a tool "starts".
type fakeExecutor struct {
	mu      sync.Mutex
	specs   []ExecSpec
	onStart func(index int, spec ExecSpec)
	procs   []*fakeProcess
}

type fakeProcess struct {
	teststub.Proc
	pid     int
	mu      sync.Mutex
	signals []string
}

func (f *fakeExecutor) Start(spec ExecSpec) (Process, error) {
	f.mu.Lock()
	index := len(f.specs)
	f.specs = append(f.specs, spec)
	f.mu.Unlock()
	if f.onStart != nil {
		f.onStart(index, spec)
	}
	proc, err := teststub.StartSimulated(teststub.Spec{Argv: spec.Argv, Env: spec.Env, Dir: spec.Dir, Stdout: spec.Stdout, Stderr: spec.Stderr})
	if errors.Is(err, teststub.ErrNotFound) {
		return nil, fmt.Errorf("%w: %v", procexec.ErrNotFound, err)
	}
	if err != nil {
		return nil, err
	}
	p := &fakeProcess{Proc: proc, pid: 4000 + index}
	f.mu.Lock()
	f.procs = append(f.procs, p)
	f.mu.Unlock()
	return p, nil
}

func (p *fakeProcess) Pid() int { return p.pid }

func (p *fakeProcess) Signal(sig os.Signal) error {
	name := map[os.Signal]string{syscall.SIGTERM: "SIGTERM", syscall.SIGINT: "SIGINT", syscall.SIGKILL: "SIGKILL"}[sig]
	p.mu.Lock()
	p.signals = append(p.signals, name)
	p.mu.Unlock()
	p.Proc.(interface{ Deliver(string) }).Deliver(name)
	return nil
}

func (p *fakeProcess) Wait() (ExecResult, error) {
	r, err := p.Proc.Wait()
	return ExecResult{Exited: r.Exited, ExitCode: r.ExitCode, Signal: r.Signal}, err
}

func (p *fakeProcess) sent() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.signals)
}

// attemptRig is a Launcher over a fake Executor and a fake MkdirTemp.
type attemptRig struct {
	exec    *fakeExecutor
	tmp     string // the worker's temporary directory
	madeDir string // the private directory MkdirTemp made
	stderr  *bytes.Buffer
	stdout  *bytes.Buffer
	signals chan os.Signal
	mkdirs  []string
	failMk  error
}

func newRig(t *testing.T) *attemptRig {
	t.Helper()
	return &attemptRig{exec: &fakeExecutor{}, tmp: t.TempDir(), stderr: &bytes.Buffer{}, stdout: &bytes.Buffer{}, signals: make(chan os.Signal, 4)}
}

func (r *attemptRig) launcher() Launcher {
	return Launcher{
		Exec: r.exec,
		MkdirTemp: func(dir, pattern string) (string, error) {
			r.mkdirs = append(r.mkdirs, dir+"|"+pattern)
			if r.failMk != nil {
				return "", r.failMk
			}
			made, err := os.MkdirTemp(r.tmp, pattern)
			r.madeDir = made
			return made, err
		},
		Stdout: r.stdout, Stderr: r.stderr, Signals: r.signals,
	}
}

// planFor builds a render plan for frame 2 of a new bundle, its environment driving the stub with
// script.
func planFor(t *testing.T, script teststub.Script) (Plan, string) {
	t.Helper()
	install := fakeInstall(t, teststub.SelfContained)
	m := testManifest()
	root := writeBundle(t, m)
	plan, err := NewPlan(requestFor(root, 2), m, install, append(workerEnv(), teststub.EnvScript+"="+teststub.NewScript(t, script)), osStat{})
	if err != nil {
		t.Fatal(err)
	}
	return plan, root
}

func writeOutputs(t *testing.T, root string, names ...string) {
	t.Helper()
	for _, name := range names {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("image"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAttemptRunsOneTaskAndTidiesUp(t *testing.T) {
	rig := newRig(t)
	plan, root := planFor(t, teststub.Script{Stdout: "tool says hi\n"})
	var rc string
	var mode os.FileMode
	var staleAtStart bool
	var home string
	rig.exec.onStart = func(_ int, spec ExecSpec) {
		for _, entry := range spec.Env {
			if value, ok := strings.CutPrefix(entry, "ORENDERHOME="); ok {
				home = value
			}
		}
		data, _ := os.ReadFile(filepath.Join(home, ".orenderrc"))
		rc = string(data)
		if info, err := os.Stat(filepath.Join(home, ".orenderrc")); err == nil {
			mode = info.Mode().Perm()
		}
		_, err := os.Stat(filepath.Join(root, "output/shot.0002.tif"))
		staleAtStart = err == nil
		writeOutputs(t, root, "output/shot.0002.tif", "output/shot.0002.z")
	}
	writeOutputs(t, root, "output/shot.0002.tif") // a stale one, left by an earlier attempt

	outcome := rig.launcher().Attempt(plan, []string{"render", "--bundle", root, "--frame", "2"})
	if outcome.Kind != KindOK {
		t.Fatalf("outcome = %+v", outcome)
	}
	if len(rig.mkdirs) != 1 || rig.mkdirs[0] != "|orender-dispatch-launch-*" {
		t.Errorf("MkdirTemp calls = %q, want one with the default directory and the pattern orender-dispatch-launch-*", rig.mkdirs)
	}
	if rel, err := filepath.Rel(root, home); err == nil && !strings.HasPrefix(rel, "..") {
		t.Errorf("the private directory %s lies inside the bundle %s", home, root)
	}
	if home != rig.madeDir || !strings.HasPrefix(home, rig.tmp) {
		t.Errorf("ORENDERHOME = %q, want the directory MkdirTemp made under %s", home, rig.tmp)
	}
	if mode != 0o600 {
		t.Errorf(".orenderrc has mode %o, want 600", mode)
	}
	if want := strings.Join(plan.RCLines, "\n") + "\n"; rc != want {
		t.Errorf(".orenderrc = %q, want exactly the plan's lines %q", rc, want)
	}
	if staleAtStart {
		t.Error("the stale output still existed when the tool started")
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Errorf("the private directory is still there after the attempt: %v", err)
	}
	if len(rig.exec.specs) == 0 {
		t.Fatal("no tool was started")
	}
	spec := rig.exec.specs[0]
	if spec.Dir != root || !slices.Equal(spec.Argv, plan.Commands[0].Argv) {
		t.Errorf("started %q in %q, want %q in %q", spec.Argv, spec.Dir, plan.Commands[0].Argv, root)
	}
	if spec.Stdout != io.Writer(rig.stdout) || spec.Stderr != io.Writer(rig.stderr) {
		t.Error("the tool does not write to the launcher's own stdout and stderr")
	}
	var oh int
	for _, entry := range spec.Env {
		if strings.HasPrefix(entry, "ORENDERHOME=") {
			oh++
		}
	}
	if oh != 1 {
		t.Errorf("%d ORENDERHOME entries in the tool's environment, want 1", oh)
	}
	if got := rig.stdout.String(); got != "tool says hi\n" {
		t.Errorf("stdout = %q: the tool's output did not reach the launcher's stream", got)
	}
}

// quoted is the way the log record writes a list of arguments: each in Go quotes, one space apart.
func quoted(args []string) string {
	parts := make([]string, len(args))
	for i, arg := range args {
		parts[i] = strconv.Quote(arg)
	}
	return strings.Join(parts, " ")
}

func TestAttemptLogRecord(t *testing.T) {
	rig := newRig(t)
	plan, root := planFor(t, teststub.Script{})
	rig.exec.onStart = func(int, ExecSpec) { writeOutputs(t, root, "output/shot.0002.tif", "output/shot.0002.z") }
	received := []string{"render", "--bundle", root, "--frame", "2"}
	rig.launcher().Attempt(plan, received)
	log := rig.stderr.String()
	lines := strings.Split(strings.TrimSpace(log), "\n")
	for _, line := range lines {
		if !strings.HasPrefix(line, "orender-dispatch launch: ") {
			t.Errorf("a line of the record does not carry the prefix: %q", line)
		}
	}
	indexOf := func(part string) int {
		for i, line := range lines {
			if strings.Contains(line, part) {
				return i
			}
		}
		t.Errorf("the record has no line with %q:\n%s", part, log)
		return -1
	}
	order := []int{
		indexOf(quoted(received)), indexOf(plan.Dir), indexOf(plan.Commands[0].Argv[0]),
		indexOf("ORENDERHOME"), indexOf(plan.RCLines[0]),
	}
	if !slices.IsSorted(order) {
		t.Errorf("the record's lines are out of order (arguments, directory, argv, environment, rc): %v", order)
	}
	for _, line := range plan.RCLines {
		indexOf(line)
	}
	for _, name := range plan.RemovedEnv {
		if !strings.Contains(log, name) {
			t.Errorf("the record does not name the removed variable %s", name)
		}
	}
	if strings.Contains(log, "/worker/") {
		t.Errorf("the record holds a value of a removed variable: %s", log)
	}
}

func TestAttemptEveryOutcomeRemovesThePrivateDirectory(t *testing.T) {
	both := []string{"output/shot.0002.tif", "output/shot.0002.z"}
	tests := []struct {
		name   string
		script teststub.Script
		write  []string
		want   Kind
	}{
		{"success", teststub.Script{}, both, KindOK},
		{"exit 1", teststub.Script{Exit: 1}, both, KindExit1},
		{"exit 255", teststub.Script{Exit: 255}, nil, KindExit255},
		{"another status", teststub.Script{Exit: 7}, both, KindExitOther},
		{"a signal", teststub.Script{DieBySignal: "SIGKILL"}, nil, KindSignal},
		{"a missing output", teststub.Script{}, []string{"output/shot.0002.tif"}, KindMissingOutput},
		{"no output at all", teststub.Script{}, nil, KindMissingOutput},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rig := newRig(t)
			plan, root := planFor(t, tc.script)
			rig.exec.onStart = func(int, ExecSpec) { writeOutputs(t, root, tc.write...) }
			outcome := rig.launcher().Attempt(plan, nil)
			if outcome.Kind != tc.want {
				t.Fatalf("outcome = %+v, want %s", outcome, tc.want)
			}
			if _, err := os.Stat(rig.madeDir); !os.IsNotExist(err) {
				t.Errorf("the private directory survived: %v", err)
			}
			if outcome.Subject != "frame 2" {
				t.Errorf("Subject = %q, want frame 2", outcome.Subject)
			}
		})
	}
}

func TestAttemptEmptyOutputIsJudgedEmpty(t *testing.T) {
	rig := newRig(t)
	plan, root := planFor(t, teststub.Script{})
	rig.exec.onStart = func(int, ExecSpec) {
		writeOutputs(t, root, "output/shot.0002.z")
		os.WriteFile(filepath.Join(root, "output/shot.0002.tif"), nil, 0o644)
	}
	if outcome := rig.launcher().Attempt(plan, nil); outcome.Kind != KindEmptyOutput {
		t.Fatalf("outcome = %+v", outcome)
	}
}

func TestAttemptStaleOutputNeverTurnsAFailureIntoASuccess(t *testing.T) {
	for _, tc := range []struct {
		name   string
		script teststub.Script
		want   Kind
	}{
		{"the tool fails", teststub.Script{Exit: 255}, KindExit255},
		{"the tool succeeds and writes nothing", teststub.Script{}, KindMissingOutput},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newRig(t)
			plan, root := planFor(t, tc.script)
			writeOutputs(t, root, "output/shot.0002.tif", "output/shot.0002.z") // left by an earlier attempt
			outcome := rig.launcher().Attempt(plan, nil)
			if outcome.Kind != tc.want {
				t.Fatalf("outcome = %+v, want %s", outcome, tc.want)
			}
			for _, name := range plan.Commands[0].ExpectedOutputs {
				if _, err := os.Stat(filepath.Join(root, name)); err == nil {
					t.Errorf("the stale output %s was not deleted", name)
				}
			}
		})
	}
}

func TestAttemptCancellationForwardsTheSignalAndTidiesUp(t *testing.T) {
	for _, sig := range []os.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			rig := newRig(t)
			plan, _ := planFor(t, teststub.Script{Hang: true, HangSeconds: 30})
			rig.exec.onStart = func(int, ExecSpec) { rig.signals <- sig }
			outcome := rig.launcher().Attempt(plan, nil)
			if outcome.Kind != KindCancelled {
				t.Fatalf("outcome = %+v, want cancelled", outcome)
			}
			want := map[os.Signal]string{syscall.SIGTERM: "SIGTERM", syscall.SIGINT: "SIGINT"}[sig]
			if len(rig.exec.procs) == 0 {
				t.Fatal("no tool was started")
			}
			if got := rig.exec.procs[0].sent(); !slices.Equal(got, []string{want}) {
				t.Errorf("the tool was sent %v, want [%s]", got, want)
			}
			if _, err := os.Stat(rig.madeDir); !os.IsNotExist(err) {
				t.Errorf("the private directory survived the cancellation: %v", err)
			}
		})
	}
}

func TestAttemptCancelledBeforeTheToolStartsStartsNothing(t *testing.T) {
	rig := newRig(t)
	plan, _ := planFor(t, teststub.Script{})
	rig.signals <- syscall.SIGTERM
	outcome := rig.launcher().Attempt(plan, nil)
	if outcome.Kind != KindCancelled || len(rig.exec.specs) != 0 {
		t.Fatalf("outcome %+v, %d tools started", outcome, len(rig.exec.specs))
	}
}

func TestAttemptPrivateDirectoryFailuresAreConfigurationErrors(t *testing.T) {
	t.Run("it cannot be created", func(t *testing.T) {
		rig := newRig(t)
		rig.failMk = errors.New("no space left")
		plan, _ := planFor(t, teststub.Script{})
		outcome := rig.launcher().Attempt(plan, nil)
		if outcome.Kind != KindConfig || !strings.Contains(outcome.Detail, "no space left") || len(rig.exec.specs) != 0 {
			t.Fatalf("outcome %+v, %d tools started", outcome, len(rig.exec.specs))
		}
		if outcome.Code() != 3 {
			t.Errorf("code %d, want 3", outcome.Code())
		}
	})
	t.Run("the file cannot be written", func(t *testing.T) {
		rig := newRig(t)
		l := rig.launcher()
		l.MkdirTemp = func(string, string) (string, error) { return filepath.Join(rig.tmp, "not-there"), nil }
		plan, _ := planFor(t, teststub.Script{})
		outcome := l.Attempt(plan, nil)
		if outcome.Kind != KindConfig || len(rig.exec.specs) != 0 {
			t.Fatalf("outcome %+v, %d tools started", outcome, len(rig.exec.specs))
		}
	})
}

func TestAttemptProgramNotFound(t *testing.T) {
	rig := newRig(t)
	plan, _ := planFor(t, teststub.Script{})
	plan.Commands[0].Argv[0] = "/nowhere/no-such-tool"
	outcome := rig.launcher().Attempt(plan, nil)
	if outcome.Kind != KindNotFound || outcome.Code() != 20 {
		t.Fatalf("outcome = %+v", outcome)
	}
	if _, err := os.Stat(rig.madeDir); !os.IsNotExist(err) {
		t.Errorf("the private directory survived: %v", err)
	}
}

func TestAttemptPreStepEntriesRunOneAfterAnotherAndFirstFailureStops(t *testing.T) {
	m := prestepManifest()
	root := writeBundle(t, m)
	install := fakeInstall(t, teststub.SelfContained)
	for _, tc := range []struct {
		name       string
		failSecond bool
		wantRun    int
		wantKind   Kind
	}{{"all succeed", false, 2, KindOK}, {"the second fails", true, 2, KindExit1}} {
		t.Run(tc.name, func(t *testing.T) {
			env := append(workerEnv(), teststub.EnvScript+"="+teststub.NewScript(t, teststub.Script{}))
			plan, err := NewPlan(preRequest(ModeShaders, root), m, install, env, osStat{})
			if err != nil {
				t.Fatal(err)
			}
			// Three entries: add a third that must not run after a failure.
			plan.Commands = append(plan.Commands, plan.Commands[1])
			plan.Commands[2].Subject = "shader third.sl"
			rig := newRig(t)
			var order []string
			rig.exec.onStart = func(i int, spec ExecSpec) {
				order = append(order, spec.Argv[len(spec.Argv)-1])
				out := plan.Commands[i].ExpectedOutputs[0]
				if i == 1 && tc.failSecond {
					return // writes nothing, exits 0: missing output
				}
				writeOutputs(t, root, out)
			}
			// A stale output of the first entry is deleted before the first entry runs.
			writeOutputs(t, root, plan.Commands[0].ExpectedOutputs[0])
			outcome := rig.launcher().Attempt(plan, nil)
			if tc.failSecond {
				if outcome.Kind != KindMissingOutput || outcome.Subject != plan.Commands[1].Subject || len(order) != 2 {
					t.Fatalf("outcome %+v after %v", outcome, order)
				}
				return
			}
			if outcome.Kind != KindOK || len(order) != 3 || order[0] != "shaders/wood.sl" || order[1] != "shaders/marble.sl" {
				t.Fatalf("outcome %+v after %v", outcome, order)
			}
			if len(rig.mkdirs) != 1 {
				t.Errorf("%d private directories for one mode, want 1", len(rig.mkdirs))
			}
		})
	}
}

func TestFakeExecutorMeetsTheProcessContract(t *testing.T) {
	teststub.ProcessContract(t, func(*testing.T, teststub.Behaviour) teststub.Starter { return contractStarter{&fakeExecutor{}} })
}

// contractStarter adapts an Executor to the starter of the process contract.
type contractStarter struct{ exec Executor }

type contractProc struct{ p Process }

func (c contractStarter) Start(spec teststub.Spec) (teststub.Proc, error) {
	p, err := c.exec.Start(ExecSpec{Argv: spec.Argv, Env: spec.Env, Dir: spec.Dir, Stdout: spec.Stdout, Stderr: spec.Stderr})
	if isNotFound(err) {
		return nil, errors.Join(teststub.ErrNotFound, err)
	}
	if err != nil {
		return nil, err
	}
	return contractProc{p}, nil
}

func (c contractProc) Wait() (teststub.Result, error) {
	r, err := c.p.Wait()
	if err != nil {
		return teststub.Result{}, err
	}
	if !r.Exited {
		return teststub.Result{Signal: r.Signal}, nil
	}
	return teststub.Result{Exited: true, ExitCode: r.ExitCode}, nil
}

func (c contractProc) Terminate(grace time.Duration) error { return c.p.Terminate(grace) }
