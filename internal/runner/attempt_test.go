package runner

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// attemptRig is a Runner over a fake starter and a bundle directory.
type attemptRig struct {
	r      *Runner
	f      *fakeStarter
	root   string
	runDir string
}

func newAttemptRig(t *testing.T, of func(StartSpec) behaviour) *attemptRig {
	t.Helper()
	root := t.TempDir()
	f := &fakeStarter{of: of}
	cfg := Config{
		BundleRoot: root, RunDir: filepath.Join(root, "run"), Executable: "/opt/test/orender-dispatch",
		Environ: []string{"PATH=/x", "HOME=/h"}, Starter: f, Clock: newStepClock(),
	}
	return &attemptRig{r: New(cfg), f: f, root: root, runDir: cfg.RunDir}
}

func frameTask(frame int, outputs ...string) Task {
	return Task{
		ID: "Render/frame=3", Step: "Render", Frames: []int{frame}, MaxAttempts: 1, Grace: time.Second, ExpectedOutputs: outputs,
		Argv: []string{"orender-dispatch", "launch", "render", "--bundle", "/b", "--frame", "3"},
	}
}

func TestTheLauncherExitCodeBecomesTheReason(t *testing.T) {
	tests := []struct {
		code         int
		wantReason   string
		wantExitCode *int
	}{
		{0, "ok", ptr(0)},
		{20, "openrender_not_found", nil},
		{21, "exit_1", ptr(1)},
		{22, "exit_255", ptr(255)},
		{23, "exit_nonzero", nil},
		{24, "signal", nil},
		{2, "config", nil},
		{3, "config", nil},
		{27, "cancelled", nil},
		{127, "start_error", nil},
		{1, "start_error", nil},
	}
	if len(tests) == 0 {
		t.Fatal("no cases")
	}
	for _, tc := range tests {
		t.Run(tc.wantReason+"/"+string(rune('0'+tc.code%10)), func(t *testing.T) {
			rig := newAttemptRig(t, func(StartSpec) behaviour { return behaviour{exit: tc.code} })
			res := rig.r.attempt(t.Context(), frameTask(3), 1, time.Second)
			if res.Reason != tc.wantReason {
				t.Errorf("exit %d: reason %q, want %q", tc.code, res.Reason, tc.wantReason)
			}
			if !equalPtr(res.ExitCode, tc.wantExitCode) {
				t.Errorf("exit %d: exit code %v, want %v", tc.code, deref(res.ExitCode), deref(tc.wantExitCode))
			}
			if res.LauncherExitCode == nil || *res.LauncherExitCode != tc.code {
				t.Errorf("launcher exit code %v, want %d", deref(res.LauncherExitCode), tc.code)
			}
		})
	}
}

func deref(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func equalPtr(a, b *int) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func TestALauncherKilledBySomethingElseIsASignal(t *testing.T) {
	rig := newAttemptRig(t, func(StartSpec) behaviour { return behaviour{signal: "SIGSEGV"} })
	res := rig.r.attempt(t.Context(), frameTask(3), 1, time.Second)
	if res.Reason != "signal" || res.Signal != "SIGSEGV" || res.LauncherExitCode != nil || res.ExitCode != nil {
		t.Errorf("result = %+v", res)
	}
}

func TestMissingAndEmptyOutputsAreListedByTheRunner(t *testing.T) {
	outputs := []string{"output/a.png", "output/b.png", "output/c.png"}
	rig := newAttemptRig(t, func(StartSpec) behaviour { return behaviour{exit: 25} })
	if err := os.MkdirAll(filepath.Join(rig.root, "output"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rig.root, "output/a.png"), []byte("image"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := rig.r.attempt(t.Context(), frameTask(3, outputs...), 1, time.Second)
	if res.Reason != "missing_output" || !slices.Equal(res.Files, []string{"output/b.png", "output/c.png"}) {
		t.Errorf("missing: %+v", res)
	}
	if res.ExitCode == nil || *res.ExitCode != 0 {
		t.Errorf("orender exited 0 before its output was judged: exit code %v", deref(res.ExitCode))
	}

	rig = newAttemptRig(t, func(StartSpec) behaviour { return behaviour{exit: 26} })
	if err := os.MkdirAll(filepath.Join(rig.root, "output"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"a.png": "image", "b.png": "", "c.png": ""} {
		if err := os.WriteFile(filepath.Join(rig.root, "output", name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res = rig.r.attempt(t.Context(), frameTask(3, outputs...), 1, time.Second)
	if res.Reason != "empty_output" || !slices.Equal(res.Files, []string{"output/b.png", "output/c.png"}) {
		t.Errorf("empty: %+v", res)
	}
}

func TestAStartFailureIsLauncherNotFoundOrStartError(t *testing.T) {
	tests := []struct {
		name string
		b    behaviour
		want string
	}{
		{"the launcher does not exist", behaviour{notFound: true}, "launcher_not_found"},
		{"any other failure to start", behaviour{startErr: errors.New("fork: resource temporarily unavailable")}, "start_error"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rig := newAttemptRig(t, func(StartSpec) behaviour { return tc.b })
			res := rig.r.attempt(t.Context(), frameTask(3), 1, time.Second)
			if res.Reason != tc.want || res.LauncherExitCode != nil || res.ExitCode != nil {
				t.Errorf("result = %+v, want reason %q and no exit code", res, tc.want)
			}
			if tc.want == "start_error" && res.Detail == "" {
				t.Error("start_error has no detail for the run log")
			}
		})
	}
}

func TestTheLauncherIsStartedAsTheRunnersOwnExecutable(t *testing.T) {
	rig := newAttemptRig(t, nil)
	rig.r.attempt(t.Context(), frameTask(3), 1, time.Second)
	specs := rig.f.started()
	if len(specs) != 1 {
		t.Fatalf("%d processes started, want 1", len(specs))
	}
	want := []string{"/opt/test/orender-dispatch", "launch", "render", "--bundle", "/b", "--frame", "3"}
	if !slices.Equal(specs[0].Argv, want) {
		t.Errorf("argv = %q, want %q (P-21: the command is never looked up on PATH)", specs[0].Argv, want)
	}
	if specs[0].Dir != rig.root || !slices.Equal(specs[0].Env, []string{"PATH=/x", "HOME=/h"}) {
		t.Errorf("dir %q env %q", specs[0].Dir, specs[0].Env)
	}
}

func TestEachAttemptHasItsOwnLogFiles(t *testing.T) {
	rig := newAttemptRig(t, func(StartSpec) behaviour { return behaviour{stdout: "out text\n", stderr: "err text\n"} })
	rig.r.attempt(t.Context(), frameTask(3), 1, time.Second)
	pre := frameTask(0)
	pre.ID, pre.Step, pre.Frames = "CompileShaders", "CompileShaders", []int{}
	rig.r.attempt(t.Context(), pre, 2, time.Second)
	for path, want := range map[string]string{
		"logs/Render/frame=3/attempt-1.stdout.log":      "out text\n",
		"logs/Render/frame=3/attempt-1.stderr.log":      "err text\n",
		"logs/CompileShaders/task/attempt-2.stdout.log": "out text\n",
		"logs/CompileShaders/task/attempt-2.stderr.log": "err text\n",
	} {
		got, err := os.ReadFile(filepath.Join(rig.runDir, path))
		if err != nil || string(got) != want {
			t.Errorf("%s = %q, %v, want %q", path, got, err, want)
		}
	}
}

func TestTheResultCarriesTheStartTheEndAndTheDuration(t *testing.T) {
	rig := newAttemptRig(t, nil)
	res := rig.r.attempt(t.Context(), frameTask(3), 1, time.Second)
	if res.Started.IsZero() || !res.Ended.After(res.Started) || res.Duration() != res.Ended.Sub(res.Started) {
		t.Errorf("started %v ended %v duration %v", res.Started, res.Ended, res.Duration())
	}
}

func TestTheFakeStarterMeetsTheProcessContract(t *testing.T) {
	teststub.ProcessContract(t, func(*testing.T, teststub.Behaviour) teststub.Starter { return contractStarter{&fakeStarter{}} })
}

// contractStarter adapts a ProcessStarter to the starter of the process contract.
type contractStarter struct{ s ProcessStarter }

type contractProc struct{ p Process }

func (c contractStarter) Start(spec teststub.Spec) (teststub.Proc, error) {
	p, err := c.s.Start(StartSpec{Argv: spec.Argv, Env: spec.Env, Dir: spec.Dir, Stdout: spec.Stdout, Stderr: spec.Stderr})
	if errors.Is(err, ErrNotFound) {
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
