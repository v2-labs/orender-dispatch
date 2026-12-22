package runner_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/v2-labs/orender-dispatch/internal/progress"
	"github.com/v2-labs/orender-dispatch/internal/runner"
	"github.com/v2-labs/orender-dispatch/internal/runstate"
	"github.com/v2-labs/orender-dispatch/internal/teststub"
)

// resumeRig runs a pre-step and three frames over real stub processes, in one bundle directory
// that several runs share, with the state kept in a file in its run directory.
type resumeRig struct {
	t      *testing.T
	root   string
	runDir string
	tools  string
	home   string
	record string
}

func newResumeRig(t *testing.T) *resumeRig {
	t.Helper()
	root := t.TempDir()
	tools := t.TempDir()
	teststub.LinkTools(t, tools, "orender-dispatch")
	return &resumeRig{
		t: t, root: root, runDir: filepath.Join(root, "run"), tools: tools,
		home: teststub.FakeInstall(t, teststub.SelfContained), record: filepath.Join(t.TempDir(), "records.jsonl"),
	}
}

// script writes the pre-step's file by default and each frame's own; hang makes that frame hang.
func (rig *resumeRig) script(hang int) string {
	s := teststub.Script{Writes: []teststub.FileWrite{{Path: "generated/shaders/wood.rslo", Content: "shader"}}}
	for n := 1; n <= 3; n++ {
		frame := n
		c := teststub.Case{Frame: &frame, Script: teststub.Script{Writes: []teststub.FileWrite{{Path: fmt.Sprintf("output/shot.%04d.png", n), Content: fmt.Sprintf("frame %d", n)}}}}
		if n == hang {
			c.Script = teststub.Script{Hang: true, HangSeconds: 30}
		}
		s.Cases = append(s.Cases, c)
	}
	return teststub.NewScript(rig.t, s)
}

func (rig *resumeRig) graph() *runner.Graph {
	argv := []string{"orender-dispatch", "launch", "render"}
	frames := []runner.Task{}
	for n := 1; n <= 3; n++ {
		frames = append(frames, runner.Task{
			ID: fmt.Sprintf("Render/frame=%d", n), Step: "Render", Frames: []int{n}, Argv: append(slices.Clone(argv), "-f", fmt.Sprint(n)),
			ExpectedOutputs: []string{fmt.Sprintf("output/shot.%04d.png", n)}, MaxAttempts: 1, Grace: time.Second,
		})
	}
	g, err := runner.NewGraph([]runner.StepSpec{
		{Name: "Pre", Tasks: []runner.Task{{ID: "Pre", Step: "Pre", Frames: []int{}, Argv: argv, ExpectedOutputs: []string{"generated/shaders/wood.rslo"}, MaxAttempts: 1, Grace: time.Second}}},
		{Name: "Render", DependsOn: []string{"Pre"}, Tasks: frames},
	})
	if err != nil {
		rig.t.Fatal(err)
	}
	return g
}

// run opens the state and runs the graph once, and returns the summary and the events.
func (rig *resumeRig) run(ctx context.Context, script string, mode runner.StateMode, onStart func(*watcher)) (runner.Summary, *watcher, runner.Opened) {
	rig.t.Helper()
	g := rig.graph()
	store := runstate.NewFileStore(runstate.OSFS(), rig.runDir)
	opened, err := runner.OpenState(runner.OpenInput{
		Store: store, Files: os.DirFS(rig.root), Mode: mode, Tasks: g.Tasks(),
		Identity: runstate.Identity{ManifestSHA256: "m", TemplateSHA256: "t", ParametersSHA256: "p"},
		NewRunID: func() (string, error) { return runstate.NewRunID(rigRandom{}) },
	})
	if err != nil {
		rig.t.Fatalf("OpenState: %v", err)
	}
	w := newWatcher()
	if onStart != nil {
		onStart(w)
	}
	r := runner.New(runner.Config{
		Bundle: rig.root, BundleRoot: rig.root, RunDir: rig.runDir, Executable: filepath.Join(rig.tools, "orender-dispatch"),
		Environ: []string{teststub.EnvScript + "=" + script, teststub.EnvRecord + "=" + rig.record, "ORENDERHOME=" + rig.home},
		Starter: procStarter{}, Emitter: w, Options: runner.Options{Processes: 1, Threads: 2}, Store: store, Opened: &opened,
	})
	return r.Run(ctx, g), w, opened
}

type rigRandom struct{}

func (rigRandom) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(i + 1)
	}
	return len(p), nil
}

// frames are the frames of the records after the first n, sorted: -1 is the pre-step.
func (rig *resumeRig) framesAfter(n int) []int {
	var out []int
	for _, rec := range teststub.ReadRecords(rig.t, rig.record)[n:] {
		out = append(out, rec.Frame)
	}
	slices.Sort(out)
	return out
}

func (rig *resumeRig) state() runstate.State {
	rig.t.Helper()
	s, err := runstate.NewFileStore(runstate.OSFS(), rig.runDir).Load()
	if err != nil {
		rig.t.Fatalf("loading the state: %v", err)
	}
	return s
}

func TestResumeRendersNothingThatWasDoneAndEverythingThatWasNot(t *testing.T) {
	rig := newResumeRig(t)

	// Run 1: cancelled while frame 3 renders. The pre-step and frames 1 and 2 are done.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if recs := teststub.ReadRecords(t, rig.record); len(recs) > 0 && recs[len(recs)-1].Frame == 3 {
				break
			}
		}
		cancel()
	}()
	sum, _, _ := rig.run(ctx, rig.script(3), runner.StateAuto, nil)
	if sum.ExitCode != runner.ExitCancelled || sum.StateError != nil {
		t.Fatalf("run 1: %+v", sum)
	}
	if got := rig.framesAfter(0); !slices.Equal(got, []int{-1, 1, 2, 3}) {
		t.Fatalf("run 1 started the stub for frames %v, want the pre-step and frames 1, 2, 3", got)
	}
	saved := rig.state()
	for _, id := range []string{"Pre", "Render/frame=1", "Render/frame=2"} {
		if task := saved.Tasks[id]; task.State != runstate.TaskSucceeded || len(task.Outputs) != 1 || len(task.Attempts) != 1 {
			t.Errorf("after the cancel %s = %+v", id, task)
		}
	}
	for _, id := range []string{"Render/frame=3", "Render/frame=4"} {
		if task, ok := saved.Tasks[id]; ok && task.State == runstate.TaskSucceeded {
			t.Errorf("after the cancel %s is recorded as done: %+v", id, task)
		}
	}
	if saved.RunID == "" {
		t.Error("the state has no run id")
	}
	runID := saved.RunID
	seen := len(teststub.ReadRecords(t, rig.record))

	// Run 2: resumed. Nothing that was done is rendered again; the rest is.
	sum, w, opened := rig.run(t.Context(), rig.script(0), runner.StateAuto, nil)
	if sum.ExitCode != 0 || sum.Counts != (progress.Counts{Succeeded: 1, Skipped: 3}) {
		t.Fatalf("run 2: %+v", sum)
	}
	if !opened.Resumed || !slices.Equal(opened.Skip, []string{"Pre", "Render/frame=1", "Render/frame=2"}) {
		t.Errorf("run 2 opened %+v", opened)
	}
	if got := rig.framesAfter(seen); !slices.Equal(got, []int{3}) {
		t.Errorf("run 2 rendered frames %v, want only the one that was not done", got)
	}
	if got := rig.state().RunID; got != runID {
		t.Errorf("the run id changed on resume: %s then %s", runID, got)
	}
	for _, id := range []string{"Pre", "Render/frame=1", "Render/frame=2"} {
		got := lastOf(w.task(id))
		if got.State != progress.StateSkipped || got.Reason != "outputs-match" {
			t.Errorf("%s ended as %+v", id, got)
		}
	}
	seen = len(teststub.ReadRecords(t, rig.record))

	// Run 3: a frame's output is changed and the pre-step's is deleted: those two, and no other,
	// are done again.
	if err := os.WriteFile(filepath.Join(rig.root, "output", "shot.0001.png"), []byte("changed by someone"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(rig.root, "generated", "shaders", "wood.rslo")); err != nil {
		t.Fatal(err)
	}
	sum, _, _ = rig.run(t.Context(), rig.script(0), runner.StateAuto, nil)
	if sum.ExitCode != 0 || sum.Counts != (progress.Counts{Succeeded: 2, Skipped: 2}) {
		t.Fatalf("run 3: %+v", sum)
	}
	if got := rig.framesAfter(seen); !slices.Equal(got, []int{-1, 1}) {
		t.Errorf("run 3 started the stub for frames %v, want the pre-step and frame 1", got)
	}
	seen = len(teststub.ReadRecords(t, rig.record))

	// Run 4: everything is done and matches, so nothing starts at all.
	sum, _, _ = rig.run(t.Context(), rig.script(0), runner.StateAuto, nil)
	if sum.ExitCode != 0 || sum.Counts != (progress.Counts{Skipped: 4}) {
		t.Fatalf("run 4: %+v", sum)
	}
	if got := rig.framesAfter(seen); len(got) != 0 {
		t.Errorf("run 4 started the stub for frames %v, want none", got)
	}

	// Run 5: --restart renders everything again.
	sum, _, opened = rig.run(t.Context(), rig.script(0), runner.StateRestart, nil)
	if sum.ExitCode != 0 || sum.Counts != (progress.Counts{Succeeded: 4}) || opened.Resumed {
		t.Fatalf("run 5: %+v %+v", sum, opened)
	}
}
