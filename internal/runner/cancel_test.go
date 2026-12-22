package runner_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/procexec"
	"github.com/v2-labs/orender-dispatch/internal/progress"
	"github.com/v2-labs/orender-dispatch/internal/runner"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// TestMain makes the test binary the stand-in of orender-dispatch: the runner starts it through
// a symlink, and it behaves as the stub orender the script says (it hangs, ignores SIGTERM,
// starts a grandchild). One TestMain serves the internal tests of the package too.
func TestMain(m *testing.M) {
	if handled, code := teststub.Dispatch(map[string]func([]string) int{"orender-dispatch": teststub.Orender}); handled {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

// procStarter is the runner's ProcessStarter over the real procexec.
type procStarter struct{}

type procHandle struct{ p *procexec.Process }

func (procStarter) Start(spec runner.StartSpec) (runner.Process, error) {
	p, err := procexec.Start(procexec.StartSpec{Argv: spec.Argv, Env: spec.Env, Dir: spec.Dir, Stdout: spec.Stdout, Stderr: spec.Stderr})
	if errors.Is(err, procexec.ErrNotFound) {
		return nil, fmt.Errorf("%w: %v", runner.ErrNotFound, err)
	}
	if err != nil {
		return nil, err
	}
	return procHandle{p}, nil
}

func (h procHandle) Wait() (runner.ExitStatus, error) {
	s, err := h.p.Wait()
	if s.Signal != "" {
		return runner.ExitStatus{Signal: s.Signal}, err
	}
	return runner.ExitStatus{Exited: true, ExitCode: s.ExitCode}, err
}

func (h procHandle) Terminate(grace time.Duration) error { return h.p.Terminate(grace) }

// watcher is an Emitter that keeps the events and tells when a task has started.
type watcher struct {
	mu      sync.Mutex
	events  []progress.Event
	started map[string]chan struct{}
}

func newWatcher(ids ...string) *watcher {
	w := &watcher{started: map[string]chan struct{}{}}
	for _, id := range ids {
		w.started[id] = make(chan struct{})
	}
	return w
}

func (w *watcher) Emit(e progress.Event) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.events = append(w.events, e)
	if t, ok := e.(*progress.TaskEvent); ok && t.State == progress.StateStarted {
		if ch := w.started[t.TaskID]; ch != nil {
			close(ch)
			delete(w.started, t.TaskID)
		}
	}
}

func (w *watcher) task(id string) []*progress.TaskEvent {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []*progress.TaskEvent
	for _, e := range w.events {
		if t, ok := e.(*progress.TaskEvent); ok && t.TaskID == id {
			out = append(out, t)
		}
	}
	return out
}

// cancelRig is a runner over real processes that run the stub script.
type cancelRig struct {
	r      *runner.Runner
	graph  *runner.Graph
	w      *watcher
	record string
	pidDir string
}

// newCancelRig builds a graph of a pre-step "Pre" and two frame tasks, all running the stub
// with script, over real processes, with the options given.
func newCancelRig(t *testing.T, script teststub.Script, opts runner.Options) *cancelRig {
	t.Helper()
	root := t.TempDir()
	tools := t.TempDir()
	teststub.LinkTools(t, tools, "orender-dispatch")
	pidDir := t.TempDir()
	if script.Hang && script.HangSeconds == 0 {
		script.HangSeconds = 30 // a bound for a stub that a failing test leaves behind
	}
	script.GrandchildPIDFile = filepath.Join(pidDir, "grandchild.pid")
	record := filepath.Join(t.TempDir(), "records.jsonl")
	argv := []string{"orender-dispatch", "launch", "render"}
	graph, err := runner.NewGraph([]runner.StepSpec{
		{Name: "Pre", Tasks: []runner.Task{{ID: "Pre", Step: "Pre", Frames: []int{}, Argv: argv, MaxAttempts: 1, Grace: time.Second}}},
		{Name: "Render", DependsOn: []string{"Pre"}, Tasks: []runner.Task{
			{ID: "Render/frame=1", Step: "Render", Frames: []int{1}, Argv: argv, MaxAttempts: 1, Grace: time.Second},
			{ID: "Render/frame=2", Step: "Render", Frames: []int{2}, Argv: argv, MaxAttempts: 1, Grace: time.Second},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	w := newWatcher("Pre")
	opts.Processes, opts.Threads = 2, 2
	r := runner.New(runner.Config{
		Bundle: root, BundleRoot: root, RunDir: filepath.Join(root, "run"), Executable: filepath.Join(tools, "orender-dispatch"),
		Environ: []string{teststub.EnvScript + "=" + teststub.NewScript(t, script), teststub.EnvRecord + "=" + record},
		Starter: procStarter{}, Emitter: w, Options: opts,
	})
	return &cancelRig{r: r, graph: graph, w: w, record: record, pidDir: pidDir}
}

// awaitRecord waits until the stub has started and written its record, and says whether it did.
func (c *cancelRig) awaitRecord() bool {
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if info, err := os.Stat(c.record); err == nil && info.Size() > 0 {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func (c *cancelRig) waitForRecord(t *testing.T) {
	t.Helper()
	if !c.awaitRecord() {
		t.Fatal("the stub never started")
	}
}

func lastOf(events []*progress.TaskEvent) *progress.TaskEvent {
	if len(events) == 0 {
		return &progress.TaskEvent{}
	}
	return events[len(events)-1]
}

func TestATimeoutSendsSIGTERMThenSIGKILLAfterTheGrace(t *testing.T) {
	tests := []struct {
		name       string
		ignoreTerm bool
		minimum    time.Duration
	}{
		{"a launcher that dies on SIGTERM ends at once", false, 0},
		{"a launcher that ignores SIGTERM is killed after the grace", true, time.Second},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rig := newCancelRig(t, teststub.Script{Hang: true, IgnoreSIGTERM: tc.ignoreTerm}, runner.Options{Timeout: 300 * time.Millisecond, Grace: time.Second})
			began := time.Now()
			sum := rig.r.Run(t.Context(), rig.graph)
			took := time.Since(began)
			if sum.ExitCode != runner.ExitTaskFailed {
				t.Fatalf("exit %d, want %d: %+v", sum.ExitCode, runner.ExitTaskFailed, sum)
			}
			last := lastOf(rig.w.task("Pre"))
			if last.State != progress.StateFailed || last.Result == nil || last.Result.Reason != "timeout" {
				t.Fatalf("the pre-step ended as %+v, result %+v", last, last.Result)
			}
			if took < 300*time.Millisecond+tc.minimum {
				t.Errorf("Run took %v: the process was not given its %v of grace", took, tc.minimum)
			}
			if took > 10*time.Second {
				t.Errorf("Run took %v", took)
			}
			for _, id := range []string{"Render/frame=1", "Render/frame=2"} {
				if got := lastOf(rig.w.task(id)); got.State != progress.StateCancelled || got.Reason != "dependency-failed" {
					t.Errorf("%s ended as %+v, want cancelled with dependency-failed", id, got)
				}
			}
		})
	}
}

func TestACancelledRunEndsTheAttemptAndStartsNothingElse(t *testing.T) {
	rig := newCancelRig(t, teststub.Script{Hang: true}, runner.Options{Grace: time.Second})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := rig.w.started["Pre"] // taken before Run: Emit removes it from the map
	go func() {
		<-started
		rig.awaitRecord()
		cancel()
	}()
	sum := rig.r.Run(ctx, rig.graph)
	if sum.ExitCode != runner.ExitCancelled {
		t.Fatalf("exit %d, want %d: %+v", sum.ExitCode, runner.ExitCancelled, sum)
	}
	pre := lastOf(rig.w.task("Pre"))
	if pre.State != progress.StateCancelled || pre.Reason != "user-cancelled" || pre.Result == nil || pre.Result.Reason != "cancelled" || pre.Attempt != 1 {
		t.Errorf("the running pre-step ended as %+v, result %+v", pre, pre.Result)
	}
	for _, id := range []string{"Render/frame=1", "Render/frame=2"} {
		got := lastOf(rig.w.task(id))
		if got.State != progress.StateCancelled || got.Reason != "run-cancelled" || got.Attempt != 0 || got.Result != nil {
			t.Errorf("%s ended as %+v", id, got)
		}
		for _, e := range rig.w.task(id) {
			if e.State == progress.StateStarted {
				t.Errorf("%s started although the run was cancelled during the pre-step", id)
			}
		}
	}
	if n := len(teststub.ReadRecords(t, rig.record)); n != 1 {
		t.Errorf("%d launchers started, want only the pre-step's", n)
	}
	if sum.Counts.Cancelled != 3 {
		t.Errorf("counts = %+v", sum.Counts)
	}
}

func TestTheWholeGroupIsGoneWithinTheGracePlusFiveSeconds(t *testing.T) {
	const grace = time.Second
	for _, ignoreTerm := range []bool{false, true} {
		t.Run(fmt.Sprintf("ignore SIGTERM %v", ignoreTerm), func(t *testing.T) {
			rig := newCancelRig(t, teststub.Script{Hang: true, SpawnGrandchild: true, IgnoreSIGTERM: ignoreTerm}, runner.Options{Grace: grace})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan runner.Summary)
			go func() { done <- rig.r.Run(ctx, rig.graph) }()
			rig.waitForRecord(t)
			pid := waitForPID(t, filepath.Join(rig.pidDir, "grandchild.pid"))
			if err := syscall.Kill(pid, 0); err != nil {
				t.Fatalf("the grandchild %d is not alive before the cancel: %v", pid, err)
			}
			began := time.Now()
			cancel()
			select {
			case sum := <-done:
				if sum.ExitCode != runner.ExitCancelled {
					t.Errorf("exit %d", sum.ExitCode)
				}
			case <-time.After(grace + 5*time.Second):
				t.Fatal("Run did not return within the grace period plus 5 seconds")
			}
			deadline := began.Add(grace + 5*time.Second)
			for syscall.Kill(pid, 0) == nil {
				if time.Now().After(deadline) {
					_ = syscall.Kill(pid, syscall.SIGKILL)
					t.Fatalf("the grandchild %d is still alive %v after the cancel", pid, time.Since(began))
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
}

func waitForPID(t *testing.T, file string) int {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(file); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 0 {
				return pid
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no grandchild pid in %s", file)
	return 0
}
